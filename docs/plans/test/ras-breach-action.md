# Test plan — `ras-breach-action_test.go`

> **Read `docs/plans/test/GENERAL.md` first.** It holds the shared context this
> plan assumes: the testing tiers, the `testdata/` convention, the cc-go-sdk
> `PluginManager` construction (including `cc.ConnectStores` and the `go.mod`
> `replace` policy), the test-data spec, and the CI/env setup. This file is
> self-contained for everything *specific* to the ras-breach-extract action test.
>
> This plan **replaces** the previous 14-line stub (which targeted the wrong
> package path and the wrong fixture location). It also supersedes the related
> `ras-breach-extract.md` stub: the reader functions in `ras-breach-extract.go`
> (`NewRasBreachData`, `FlowAreas2D`, `ConnectionNames`, `BreachData`) are
> exercised here **only as part of the `Run()` adapter** — they are not
> decomposed into their own direct tests. If a dedicated reader plan is ever
> wanted, split it out; this plan covers exactly the action file named below.

- **Test file:** `internal/actions/extract/hdf/ras-breach-action_test.go` —
  **new**
- **Package:** `package hdf` (same package as the action — required, because
  `breachRecordsToJsonAccumulatorMap`, `breachAtTimeIndex`, `getThresholdDuration`,
  `getattr`, `get2dStringArrayAttr` and the `writerAccumulator` global are all
  unexported).
- **Production file under test:**
  `internal/actions/extract/hdf/ras-breach-action.go` (the *only* production
  file the implementer needs to read, in addition to this plan + `GENERAL.md`).
  The file `internal/actions/extract/hdf/ras-breach-extract.go` is a
  **dependency**, not under test: its exported symbols (`NewRasBreachData`,
  `RasBreach`, `BreachData`, `BreachRecord`, `GetBreachRecord`, `Max`,
  `BreachFlowColumnName`, …) are called by the action and the test, and their
  signatures are given in the appendix.
- **Fixtures:**
  - `internal/actions/extract/hdf/testdata/breach-src.hdf` — **new** (created
    once by `h5copy` from the Duwamish results file; see Fixtures below).
  - `internal/actions/extract/hdf/testdata/ras-extract.payload.json` — existing;
    used as the shape reference for the payload (not read by the test — the test
    builds the payload **in-memory**; see Setup).

**Covers:** `RasBreachExtractAction.Run` (adapter) + the action file's own logic:
`JsonBreachDataExtractWriter.Write`, `breachRecordsToJsonAccumulatorMap`,
`GetBreachRecord`, `breachAtTimeIndex`, `getThresholdDuration`, `Max`,
`BreachData.ColumnIndexMap`.

---

## Testing strategy — split by what is actually under test

The breach-action *logic* (record computation: breach index lookup, max
aggregation, threshold-duration computation, NaN→nil mapping, JSON-accumulator
shaping) lives entirely in **plain functions with plain arguments** in
`ras-breach-action.go` and its companion `ras-breach-extract.go`:
`GetBreachRecord`, `breachAtTimeIndex`, `getThresholdDuration`, `Max`,
`breachRecordsToJsonAccumulatorMap`, `JsonBreachDataExtractWriter.Write`,
`ColumnIndexMap`. **None of them touch `cc-go-sdk`** — they take strings, a
`*BreachData`, and `[]BreachRecord` and return a `BreachRecord` / maps. So the
logic is tested **directly, with no `cc.PluginManager`**, against a small
**synthetic** `BreachData` whose values are chosen so every branch has a
non-tautological golden (below).

`Run()` is a thin *adapter* (parse attributes → build the results-file path
from `MODEL_DIR` → open via `NewRasBreachData` → walk flow areas/connections →
write JSON → `Put` to the output store). It is the only piece that wires in the
SDK, and it gets **one** `fixture`-tagged end-to-end test scoped to adapter
concerns (attribute parsing, file resolution, the `Put` to the FS store, the
top-level JSON shape). **Do not re-assert per-record computed values in the
adapter test** — that is the logic test's job. The adapter asserts *one*
representative record's identity fields (`SaConn`, `FlowArea2D`, `Event`) and
the overall record count against the fixture, because the fixture's breach
connections are known in advance (provenance below).

**No production refactor is needed** — every function the test needs is
exported or same-package-reachable today. The test file is in `package hdf`
so the unexported helpers are callable.

### Attribute inventory (verified from source)

`Run()` reads, in this order:

| Attribute | Read via | Scope | Required? | Semantics |
|---|---|---|---|---|
| `modelPrefix` | `a.Action.Attributes.GetString` → fallback `a.PluginManager.Attributes.GetStringOrFail` | action, then payload | **required** (fail-fatal at payload level) | model file name without extension; part of `<MODEL_DIR>/<prefix>.p<plan>.tmp.hdf` |
| `plan` | same pattern | action, then payload | **required** | two-char plan, e.g. `01` for `p01` |
| `outputDataSource` | `a.Action.Attributes.GetStringOrFail` | action only | **required** when not accumulating | name of the output `DataSource` the JSON is `Put` to; resolved via `Paths["extract"]` |

**Exact failure behavior of the getters** (cc-go-sdk `payload-attributes.go`,
pinned version — see Appendix B):
- `GetString` returns `(zero, error)` when the key is absent or not
  string-castable; `Run()` then falls through to the payload-level
  `GetStringOrFail`.
- `GetStringOrFail` calls `log.Fatalf("invalid value for %v", err)` when the
  key is absent or not castable. **`log.Fatalf` exits the process** — it does
  not return an error. Consequence: a missing `modelPrefix`/`plan`/`outputDataSource`
  is **not** a returnable error the test can assert on with `strings.Contains`.
  The missing-`outputDataSource` path is therefore covered by asserting the
  *happy path* only (see verification matrix, "gap" note). Do **not** write a
  test expecting `Run()` to return an error for a missing attribute — it will
  kill the test binary.

### Control flow & branches (verified from source)

1. `modelResultsPath := fmt.Sprintf("%s/%s.p%s.tmp.hdf", actions.MODEL_DIR, modelPrefix, plan)`.
   `actions.MODEL_DIR` is a package-level **`var`** (default `/sim/model`)
   initialized at import time — see wrinkle W1.
2. `NewRasBreachData(modelResultsPath)` → `util.OpenFile`; error returned
   verbatim (HDF5 open error for a missing/corrupt file). **This is the only
   cleanly returnable error path** in `Run()`; it is the error-path test.
3. `FlowAreas2D()` → object names under
   `…/Unsteady Time Series/2D Flow Areas`. Error (wrapped
   `"unable to read the hdf group '%s': %s"`) returned.
4. For each flow area: `ConnectionNames(FA)`; on error `log.Printf`
   `"WARNING: no or invalid 2D Hyd Conn datasets for %s"` and `continue`
   (non-fatal).
5. For each connection: `BreachData(FA, conn)`; on error `log.Printf`
   `"No breach configuration for %s"` and **skip** (non-fatal); on success
   append `GetBreachRecord(a.PluginManager.EventIdentifier, FA, conn, &bd)`.
   Note `EventIdentifier` comes from `cc.PluginManager.EventIdentifier`, which
   is populated from the `CC_EVENT_IDENTIFIER` env var in production — the test
   sets it explicitly (Setup) because it is a plain struct field.
6. `JsonBreachDataExtractWriter{blockname: "breach_records"}.Write(records)`
   → per record: `datasetName := record["SaConn"].(string)`,
   `dataset := fmt.Sprintf(breachPathTemplate, datasetName)`
   (`breachPathTemplate = "/Results/Unsteady/Output/Output Blocks/Base
   Output/Unsteady Time Series/2D Flow Areas/%s/2D Hyd Conn"` — note it is the
   **flow-area-name pattern reused with the connection name** as the key, so
   `block.Dataset` is a *synthetic* path, not the real dataset path),
   `writerAccumulator.Add("breach_records", datasetName, block)`.
   **`Write` always returns `nil`** — its error return is ignored in `Run()`.
7. `json.Marshal(&writerAccumulator)` — note this marshals the
   `writerAccumulatorImpl` struct (a `map[string][]map[string]any` under the
   exported `Data` field) as a **JSON object keyed by block name**.
8. `a.Action.Put(PutOpInput{SrcReader: bytes.NewReader(json), DataSourceName:
   outputDataSource, PathKey: "extract"})` — **store-backed** (see Step-5
   classification below). `Run()` returns the `Put` error (no accumulator
   reset afterwards — unlike `ras-extract`, the accumulator is *not* cleared
   after a successful `Put`).

### Logic-function behavior (verified from source)

- `breachAtTimeIndex(bd)` → `-1` if `BreachAtTime` is NaN; otherwise the first
  `i` in `[1, len(TimeInDays))` with `TimeInDays[i-1] <= BreachAtTime &&
  TimeInDays[i] >= BreachAtTime`, returning `i-1`; `-1` if no such interval
  (e.g. breach time after the last timestep).
- `GetBreachRecord(event, fa2d, conn, bd)` → copies `FlowArea2D`/`SaConn`
  unconditionally; when `bd != nil`: `Breached = !IsNaN(BreachAtTime)`,
  `BreachStartTime = BreachAtTime`, `BreachIndex = breachAtTimeIndex(bd)`;
  `MaxHW`/`MaxTW`/`MaxBottomWidth`/`MaxFlow` = `Max(...)` over the column
  indexed by `ColumnIndexMap()`; `HWAtBreach`/`TWAtBreach` = NaN when
  `BreachIndex == -1`, else the column value at `BreachIndex`;
  `BreachProgressionDuration = getThresholdDuration(velocity col, TimeInDays,
  1.5)`.
  **Wrinkle W4:** `ColumnIndexMap()` returns only keys that were found; a
  missing column name yields index `0` from the map lookup (zero value),
  silently reading the first column. The synthetic `BreachData` in the unit
  tests always supplies all five column names, so this branch is not exercised
  directly — flag it as a known gap (see matrix).
- `getThresholdDuration(data, time, threshold)` → scans for the first `v >
  threshold` (`startIndex`), then the first subsequent `v < threshold`
  (`endIndex`, `break`); returns `time[endIndex] - time[startIndex]`.
  **Edge (W5):** if velocity never drops below threshold, `endIndex` stays `0`
  and the return is `time[0] - time[startIndex]` (a *negative* value). If it
  never exceeds, the return is `time[0] - time[0] = 0`.
- `Max[T Number](t)` → first element wins ties and NaN: `max := t[0]`; an
  element replaces it when the current max is NaN **or** `v > max`. So
  `Max([NaN, 3, 5]) == 5`, `Max([NaN, NaN, 2]) == 2`, `Max([4, NaN, 2]) == 4`.
- `ColumnIndexMap()` → maps each of the five constant names
  (`"Breach Flow"`, `"Breach Velocity"`, `"Bottom-Width"`, `"Stage HW"`,
  `"Stage TW"`) to the index of the column whose **first** `Variable_Unit`
  string equals it (`bd.fields[i][0]`).
- `breachRecordsToJsonAccumulatorMap(recs)` → per record, a
  `map[string]any` keyed by the **Go struct field name** (`Event`, `FlowArea2D`,
  `SaConn`, `Breached`, `BreachStartTime`, `BreachIndex`, `MaxHW`, `MaxTW`,
  `MaxFlow`, `MaxBottomWidth`, `BreachProgressionDuration`, `HWAtBreach`,
  `TWAtBreach`); any float32/float64 field that is NaN becomes `nil` in the
  map (this is what makes the JSON emit `null` for `HWAtBreach` etc. on
  non-breached connections).
- `JsonBreachDataExtractWriter.Write(recs)` → for each record map:
  `datasetName := rec["SaConn"].(string)` (panics if `SaConn` is missing/non-
  string — it is always present); `writerAccumulator.Add("breach_records",
  datasetName, RasExtractorOutputBlock[float32]{Dataset: <template>, Record:
  rec})`. Returns `nil`.

---

## Tier / tag split

- **`unit`** — direct tests of `GetBreachRecord`, `breachAtTimeIndex`,
  `getThresholdDuration`, `Max`, `ColumnIndexMap`,
  `breachRecordsToJsonAccumulatorMap`, `JsonBreachDataExtractWriter.Write`,
  plus `Run()` *error-path* tests that need no HDF5 file (missing-file test)
  and no SDK store. No `RAS_RUNNER_TEST_DATA`, no CC env, no `CC_*` vars.
  These need no HDF5 C library for the pure functions, but the missing-file
  `Run()` test calls `util.OpenFile`, so it still rides on the HDF5 library
  (CI's `hdf5-base` image) — tag it `unit` anyway (it runs with zero external
  *data*).
- **`fixture`** — the single end-to-end `Run()` test: builds a small synthetic
  breach HDF5 **at test time** into `t.TempDir()`, stages it under `MODEL_DIR`,
  builds the `cc.PluginManager` from an in-memory payload, and asserts the
  written JSON. Skips cleanly (via `testutil.SkipIfNoFile` on
  `breach-src.hdf`) when the provenance fixture is absent.

  > The synthetic-at-test-time choice (instead of requiring the 502 MB Duwamish
  > file) follows the user's decision to keep this test self-contained and
  > fast. The provenance fixture `breach-src.hdf` is used only to **verify the
  > synthetic layout** matches the real thing (an `h5ls`/`h5dump` spot check in
  > the test, optional) and as the regeneration reference. All value assertions
  > are against the synthetic file, whose values are known exactly.

Env per tier: none for `unit`; `fixture` needs `CC_EVENT_IDENTIFIER` (set via
`t.Setenv` — it is read by the test, not the SDK init), and the `MODEL_DIR`
`var` override (W1). No `.env-testing-local` / local-CC vars are needed because
the test connects the payload's own `FS` store directly.

---

## Fixtures

### `breach-src.hdf` (provenance reference — new, ~10–20 MB, checked in)

One-time creation by `h5copy` from the real results file so the synthetic
builder in the test can be verified against a real layout:

```
h5copy -p testData/Duwamish_17110013.p01.hdf \
       internal/actions/extract/hdf/testdata/breach-src.hdf \
       "/Results/Unsteady/Output/Output Blocks/Base Output/Unsteady Time Series/Time" \
       "/Results/Unsteady/Output/Output Blocks/Base Output/Unsteady Time Series/2D Flow Areas"
```

Contents (verified against the real file before committing — record actual
dims/names in the test comment):
- `…/Unsteady Time Series/Time` — float64, `{1441}` (0 … 15 days at 1-hr
  steps, per the existing `ras-extractor_test.go` golden).
- `…/Unsteady Time Series/2D Flow Areas/<FA>/2D Hyd Conn/<SaConn>/Breaching
  Variables` — float32 `{1441, N}` where `N` ≥ 8, plus dataset attributes
  `Breach at` (string), `Breach at Time (Days)` (float32), `Variable_Unit`
  (2-D fixed-string array, first row `["Stage HW", "Stage TW", "Bottom-Width",
  "Breach Flow", "Breach Velocity", …]`).
- **Provenance:** `testData/Duwamish_17110013.p01.hdf` (~502 MB), which per
  `GENERAL.md` §5.3 carries the `2D Flow Areas/<FA>/2D Hyd Conn/<SaConn>/
  Breaching Variables` tree with `Breach at`, `Breach at Time (Days)`,
  `Variable_Unit` attributes. The existing `src.hdf` in this package does **not**
  contain the `2D Flow Areas` group (verified with `h5ls` — it was cut for the
  boundary-condition/summary/Time tests), so a separate extract is required.
- **Non-tautology note:** the test's *value* assertions do not depend on this
  file's data (they use the synthetic file below); this file exists so a
  reviewer can confirm the synthetic layout (group nesting, attribute names,
  `Variable_Unit` shape) is faithful to a real RAS output. The end-to-end test
  asserts `Run()` against the synthetic file, not this one.

### Synthetic breach HDF5 (built at test time — the actual input)

`buildSyntheticBreachHdf(t, path)` writes, with `go-hdf5` (Appendix B):

| Object | Type / dims | Values (exact) |
|---|---|---|
| `…/Unsteady Time Series/Time` | float64 `{5}` | `[0, 1, 2, 3, 4]` |
| `…/2D Flow Areas/FA1/2D Hyd Conn/C1/Breaching Variables` | float32 `{5, 8}` | col0 `Stage HW` = `[10, 11, 12, 13, 14]`; col1 `Stage TW` = `[5, 6, 7, 8, 9]`; col2 `Bottom-Width` = `[1, 2, 3, 4, 5]`; col3 `Breach Flow` = `[0, 10, 20, 30, 40]`; col4 `Breach Velocity` = `[0, 2, 3, 1, 0]`; cols5–7 = `0` (padding) |
| attrs on that dataset | — | `Breach at` = `"2025-01-01 12:00:00"`; `Breach at Time (Days)` = `2.0` (float32); `Variable_Unit` = `{"Stage HW","Stage TW","Bottom-Width","Breach Flow","Breach Velocity","x","y","z"}` |
| `…/2D Flow Areas/FA1/2D Hyd Conn/C2/Breaching Variables` | float32 `{5, 8}` | all zeros, **except** col4 `Breach Velocity` = `[0, 2, 0, 0, 0]` |
| attrs on that dataset | — | `Breach at` = `""`; `Breach at Time (Days)` = **NaN** (float32); `Variable_Unit` same 8 names |

**Expected records (the golden — computed by hand from the above):**
- **C1:** `Breached=true`, `BreachStartTime=2.0`, `BreachIndex=1` (Time[1]=1 ≤
  2.0 ≤ Time[2]=2), `MaxHW=14`, `MaxTW=9`, `MaxBottomWidth=5`, `MaxFlow=40`,
  `HWAtBreach=11`, `TWAtBreach=6`, `BreachProgressionDuration = time[2] -
  time[1] = 2 - 1 = 1.0` (velocity `[0,2,3,1,0]`: first `>1.5` at i=1, first
  `<1.5` after that at i=2 → `time[2]-time[1]`).
- **C2:** `Breached=false`, `BreachStartTime=NaN`, `BreachIndex=-1`,
  `MaxHW=0`, `MaxTW=0`, `MaxBottomWidth=0`, `MaxFlow=0`, `HWAtBreach=NaN`,
  `TWAtBreach=NaN`, `BreachProgressionDuration = time[2] - time[1] = 1.0`
  (velocity `[0,2,0,0,0]`: first `>1.5` at i=1, first `<1.5` after at i=2 →
  `time[2]-time[1]` = `1.0`).

  > C1's and C2's durations are both `1.0` but derived from *different*
  velocity crossings (C1 stays above threshold through i=2; C2 drops at i=2).
  If the implementer wants a zero-duration case, add a third connection C3
  with velocity all `0`.

**Non-tautology:** C1 and C2 differ in every field except `Event`, so the
"records are distinct and correctly attributed" assertion is meaningful, and
C2's NaN→`null` JSON fields pin the NaN mapping in the end-to-end path.

### Payload (in-memory — no fixture file)

The test does **not** read a payload file. It builds a `cc.Payload` literal in
Go (shape per `testdata/ras-extract.payload.json`):

- `Attributes`: `{"modelPrefix": "synthetic", "plan": "01"}` (payload level —
  exercises the `GetString`-fails-then-fallback path; the action-level
  attributes do **not** carry `modelPrefix`/`plan`).
- `Stores`: one `FS` store, name `data`, `Parameters: {"root": <storeRoot>}`
  (set to `t.TempDir()` at test time).
- `Outputs`: one `DataSource` name `breachout`, `StoreName: "data"`,
  `Paths: {"extract": "extract/ras-breach.json"}`.
- `Actions`: one action `Name: "ras-breach-extract"`, `Type:
  "ras-breach-extract"`, `Attributes: {"outputDataSource": "breachout"}`.

This mirrors the payload the production compute run would send, minus the
`inputs` (the action never reads an input data source — it reads the file
directly from `MODEL_DIR`).

---

## Setup

- **Skip helpers:** reuse the package helpers already in
  `ras-extractor_test.go` (`resetAccumulator(t)`, `setModelDir(t, dir)`,
  `accumulatorJson(t)`, `blockFor[T](t, block, ds)`, `floatClose`, `toFloat`)
  and `copyFile(src, dest)` from `ras-extract-action_test.go`. For the
  `fixture` test, call `testutil.SkipIfNoFile(t, "breach-src.hdf")` **only** if
  the test spot-checks the provenance file; the synthetic path itself needs no
  skip (it is always buildable).
- **`unit` logic tests:** no setup. Construct `BreachData` literals directly:
  ```go
  bd := &BreachData{
      BreachAt:        "2025-01-01 12:00:00",
      BreachAtTime:    2.0,
      TimeInDays:      []float64{0, 1, 2, 3, 4},
      BreachingVariablesData: [][]float32{ /* cols, see Fixtures */ },
      fields: [][]string{{"Stage HW"},{"Stage TW"},{"Bottom-Width"},
                         {"Breach Flow"},{"Breach Velocity"},{"x"},{"y"},{"z"}},
  }
  ```
  (`fields` is unexported but the test is in `package hdf`.)
- **`unit` missing-file `Run()` test:**
  - `setModelDir(t, t.TempDir())` (do **not** stage a file),
  - build the runner with an in-memory payload whose `Attributes` carry
    `modelPrefix`/`plan` (so `GetStringOrFail` does not `log.Fatalf`),
  - `Run()` must return a non-nil error (the HDF5 open error) — assert
    `err != nil` only (the exact message is HDF5-binding-specific; do not
    assert a substring).
- **`fixture` end-to-end test:**
  1. `synPath := filepath.Join(t.TempDir(), "syn.hdf")`;
     `buildSyntheticBreachHdf(t, synPath)`.
  2. `modelDir := t.TempDir()`; `copyFile(synPath, filepath.Join(modelDir,
     "synthetic.p01.tmp.hdf"))`; `setModelDir(t, modelDir)` — **not**
     `t.Setenv("MODEL_DIR", …)` (W1).
  3. `storeRoot := t.TempDir()`; set the payload's `FS` store
     `Parameters["root"] = storeRoot`; `os.MkdirAll(filepath.Join(storeRoot,
     "extract"), 0o755)` (BlockFS `PutObject` does not create parent dirs —
     same note as `ras-extract-action_test.go`'s `buildRunner`).
  4. `cc.RegisterStoreTypes(); cc.ConnectStores(&payload.Stores)` (pinned
     SDK; see Appendix B).
  5. `pm := &cc.PluginManager{Payload: payload}`; `pm.IOManager.SetParent(&pm.
     IOManager)`; `for i := range pm.Actions { pm.Actions[i].IOManager.
     SetParent(&pm.IOManager) }`; **`pm.EventIdentifier = "ev-123"`** (set
     directly — it is a plain field; production gets it from
     `CC_EVENT_IDENTIFIER` in `InitPluginManager`, which this test bypasses).
  6. `runner := RasBreachExtractAction{ActionRunnerBase:
     cc.ActionRunnerBase{ActionName: "ras-breach-extract", Action:
     pm.Actions[0], PluginManager: pm}}`; `resetAccumulator(t)` before and
     (via `t.Cleanup`) after.
  7. `Run()`; then read `filepath.Join(storeRoot, "extract",
     "ras-breach.json")` and assert.

**Wrinkles:**
- **W1 — `MODEL_DIR` is a captured `var`.** `actions.MODEL_DIR` is read at
  call time inside `Run()`, but it is a package-level `var` initialized once at
  import. `t.Setenv("MODEL_DIR", …)` has **no effect** (the var was already
  captured). Override by direct assignment with restore:
  ```go
  orig := actions.MODEL_DIR
  actions.MODEL_DIR = dir
  t.Cleanup(func() { actions.MODEL_DIR = orig })
  ```
  (This is exactly the `setModelDir` helper already in
  `ras-extractor_test.go` — reuse it.)
- **W2 — `GetStringOrFail` is `log.Fatalf`.** Do not test missing
  `modelPrefix`/`plan`/`outputDataSource` by asserting a returned error — the
  process dies. Cover `outputDataSource` absence only as a documented gap.
- **W3 — `writerAccumulator` is a package global.** Every test that calls
  `Write` or `Run()` must `resetAccumulator(t)` (which also registers a
  `t.Cleanup` reset) — otherwise records leak across tests.
- **W4 — `ColumnIndexMap` zero-value index.** A column name absent from
  `Variable_Unit` silently maps to index `0`. Not exercised (synthetic data
  always has all five names); flagged as a gap in the matrix.
- **W5 — `getThresholdDuration` negative-return edge.** Velocity never dropping
  below threshold returns `time[0] - time[startIndex]` < 0. Exercised by a
  dedicated unit test (below), not by the fixture.
- **W6 — `Put` is store-backed.** `Run()`'s only SDK call is
  `a.Action.Put(PutOpInput{SrcReader: *bytes.Reader, DataSourceName, PathKey:
  "extract"})`, which resolves the output `DataSource`, then the store, and
  calls `store.Session.(StoreWriter).Put(reader, path, "")`. The `FS`/BlockFS
  store **must be connected** (`cc.ConnectStores`) or `Put` fails with
  `"data store %s session does not implement a storewriter"`. This is the
  anti-pattern the old stub had — it implied the "no session" recipe applies;
  it does not here.

---

## Test cases

### `unit` — pure logic (no SDK, no HDF5)

- `TestBreachAtTimeIndex_Breached` — `BreachAtTime = 2.0`,
  `TimeInDays = [0,1,2,3,4]` → `1` (the interval `[1,2]` containing `2.0`
  returns `i-1 = 1`).
- `TestBreachAtTimeIndex_NaN` — `BreachAtTime = NaN` → `-1`.
- `TestBreachAtTimeIndex_NotInSeries` — `BreachAtTime = 99.0` (past the last
  timestep) → `-1` (loop ends without a match).
- `TestBreachAtTimeIndex_ExactBoundary` — `BreachAtTime = 1.0` (equals
  `TimeInDays[1]`) → `1` (the `i-1` branch: `TimeInDays[1] <= 1.0 &&
  TimeInDays[2] >= 1.0`). Pins the `i-1` (not `i`) return.
- `TestGetThresholdDuration_Normal` — velocity `[0,2,3,1,0]`, time
  `[0,1,2,3,4]`, threshold `1.5` → `1.0` (`time[2]-time[1]`; first `>1.5` at
  i=1, first `<1.5` after that at i=2).
- `TestGetThresholdDuration_NeverExceeds` — velocity all `0` → `0.0`.
- `TestGetThresholdDuration_NeverDropsBelow` (W5) — velocity `[0,2,3,3,3]`
  → `time[0] - time[1] = -1.0` (the negative edge; pins current behavior).
- `TestMax_NaNHandling` — `Max([]float32{NaN, 3, 5}) == 5`;
  `Max([]float32{4, NaN, 2}) == 4`; `Max([]float32{NaN, NaN, 2}) == 2`.
- `TestColumnIndexMap_AllColumns` — synthetic `fields` (8 columns, five known
  names at indices 0–4) → map has exactly the five expected keys with indices
  `0,1,2,3,4`; unknown names (`x`,`y`,`z`) are **not** keys.
- `TestGetBreachRecord_Breached` — C1 synthetic data → assert **all 13 fields**
  against the golden (Fixtures table): `Event`, `FlowArea2D="FA1"`,
  `SaConn="C1"`, `Breached=true`, `BreachStartTime=2.0`, `BreachIndex=1`,
  `MaxHW=14`, `MaxTW=9`, `MaxFlow=40`, `MaxBottomWidth=5`, `HWAtBreach=11`,
  `TWAtBreach=6`, `BreachProgressionDuration=1.0`.
- `TestGetBreachRecord_NotBreached` — C2 data → `Breached=false`,
  `BreachIndex=-1`, `BreachStartTime=NaN` (`math.IsNaN`), `HWAtBreach`/
  `TWAtBreach` NaN, `Max*` all `0`, `BreachProgressionDuration=1.0`.
  This is the **non-tautology** logic test: C1 and C2 differ in every
  computed field except the duration.
- `TestBreachRecordsToJSONAccumulatorMap_NaNSafe` — build a record with
  `HWAtBreach = NaN`, `TWAtBreach = NaN`, `BreachStartTime = NaN` (non-
  breached) → the returned map has `map["HWAtBreach"] == nil`,
  `map["TWAtBreach"] == nil`, `map["BreachStartTime"] == nil`, and
  `map["MaxHW"]` is the concrete `float32` value (not nil). Assert via
  `reflect.DeepEqual` on the nil entries and type-assert the non-NaN ones.
- `TestBreachRecordsToJSONAccumulatorMap_FieldNames` — the map keys are exactly
  the 13 Go struct field names (guard against a struct rename silently
  changing the JSON keys).
- `TestJsonBreachDataExtractWriter_Write` — `resetAccumulator(t)`; call
  `JsonBreachDataExtractWriter{blockname: "breach_records"}.Write(records)`
  with the C1+C2 record slice; assert:
  - `writerAccumulator.Data["breach_records"]` has **2** entries (one per
    `SaConn`),
  - the C1 entry's key is `"C1"` and its value is a
    `RasExtractorOutputBlock[float32]` with
    `Dataset == "/Results/Unsteady/Output/Output Blocks/Base Output/Unsteady
    Time Series/2D Flow Areas/C1/2D Hyd Conn"` and `Record["SaConn"] == "C1"`,
    `Record["Event"] == "ev-123"`,
  - `Write` returns `nil`.

### `unit` — `Run()` error path (no HDF5 file, no store)

- `TestRasBreachRun_MissingFile` — `setModelDir(t, t.TempDir())` (no file
  staged); in-memory payload with payload-level `modelPrefix`/`plan` and
  action-level `outputDataSource` (so no `log.Fatalf`); `Run()` returns
  `err != nil`. (The HDF5 open error; assert non-nil only — the message is
  binding-specific.)

### `fixture` — `Run()` end-to-end (one test)

- `TestRasBreachRun_EndToEnd` — per Setup steps 1–7. Assert:
  - `Run()` returns `nil`.
  - `storeRoot/extract/ras-breach.json` exists and is valid JSON.
  - Top-level is an object with a **single key `"breach_records"`** whose value
    is an array of **2** objects.
  - Each array element is `{ "<SaConn>": { "dataset": string, "record":
    object } }` (one key per entry).
  - The `"C1"` element's `record`: `Event == "ev-123"`, `FlowArea2D == "FA1"`,
    `SaConn == "C1"`, `Breached == true`, `BreachIndex == 1`, `MaxHW == 14`,
    `HWAtBreach == 11`, `TWAtBreach == 6`, `BreachProgressionDuration == 1.0`
    (float64, `1e-3` tolerance). This re-asserts **one** representative record
    end-to-end (wiring + `Put` + JSON round-trip); the full field-by-field
    golden is the unit test's job.
  - The `"C2"` element's `record`: `Breached == false`, `BreachIndex == -1`,
    `HWAtBreach == nil`, `TWAtBreach == nil`, `BreachStartTime == nil`
    (the NaN→`null` mapping through the real JSON marshal).
  - **Do not** assert the accumulator is empty afterwards — `Run()` does not
    reset it after `Put` (unlike `ras-extract`). `resetAccumulator(t)`'s
    `t.Cleanup` handles teardown.

---

## Synthetic data

Built at test time by `buildSyntheticBreachHdf(t, path)` using `go-hdf5`
(Appendix B): create the nested group path in one `f.CreateGroup("/a/b/c")`
call (parents are created), `f.CreateDataset("…", hdf5.T_NATIVE_DOUBLE, dspace)`
for `Time`, `hdf5.T_NATIVE_FLOAT` for the two `Breaching Variables` datasets,
write flat row-major slices, then set the three dataset attributes:
`ds.SetAttribute("Breach at", "…")` (string),
`ds.SetAttribute("Breach at Time (Days)", float32)` (use NaN via
`math.NaN()` for C2), and the `Variable_Unit` attribute as a 2-D fixed-string
array matching the shape `get2dStringArrayAttr` /
`hdf5.Attribute.ReadFixedStringArray` expects (a `[][]string` where every
inner slice has the same length). If `SetAttribute` for the 2-D string array
fights the binding, commit a ~1 KB `breach-attrs.h5` template instead and
`h5copy` the attributes onto the synthetic datasets — but try the in-test path
first (self-contained).

The C1/C2 values are fixed in the **Fixtures** table above; the test asserts
against that table, not against the file (no re-read-and-compare).

---

## Verification matrix

| Concern | Caught by |
|---|---|
| Breach index = `i-1` for the containing interval | `TestBreachAtTimeIndex_Breached`, `_ExactBoundary` |
| `BreachIndex = -1` when not breached (NaN) | `TestBreachAtTimeIndex_NaN`, `TestGetBreachRecord_NotBreached` |
| `BreachIndex = -1` when time past series end | `TestBreachAtTimeIndex_NotInSeries` |
| Threshold duration computed over the `> / <` crossing | `TestGetThresholdDuration_Normal`, `TestGetBreachRecord_Breached` |
| Threshold duration zero when never exceeded | `TestGetThresholdDuration_NeverExceeds`, `TestGetBreachRecord_NotBreached` |
| Threshold duration negative edge (never drops below) | `TestGetThresholdDuration_NeverDropsBelow` (W5) |
| `Max` ignores/replaces NaN correctly | `TestMax_NaNHandling` |
| Column lookup by `Variable_Unit` name (not hard-coded index) | `TestColumnIndexMap_AllColumns`, `TestGetBreachRecord_Breached` (MaxHW=14 comes from col0, MaxFlow=40 from col3 — a wrong-column mix-up changes the golden) |
| **Missing `Variable_Unit` column silently maps to index 0** | **GAP — not exercised** (synthetic data always has all five names). Flag for a future test or production hardening; do not add a test that depends on undefined behavior. |
| `HWAtBreach`/`TWAtBreach` = NaN when `BreachIndex == -1` | `TestGetBreachRecord_NotBreached` |
| NaN float fields become `nil` in the record map | `TestBreachRecordsToJSONAccumulatorMap_NaNSafe`, `TestRasBreachRun_EndToEnd` (C2 `null`s in JSON) |
| JSON record keys = Go struct field names | `TestBreachRecordsToJSONAccumulatorMap_FieldNames` |
| One accumulator entry per `SaConn`, keyed by `SaConn` | `TestJsonBreachDataExtractWriter_Write`, `TestRasBreachRun_EndToEnd` (2 entries) |
| `block.Dataset` uses `breachPathTemplate` with the `SaConn` name | `TestJsonBreachDataExtractWriter_Write` |
| `Event` field carries `PluginManager.EventIdentifier` | `TestJsonBreachDataExtractWriter_Write`, `TestRasBreachRun_EndToEnd` (`"ev-123"`) |
| Results path = `MODEL_DIR/<prefix>.p<plan>.tmp.hdf` | `TestRasBreachRun_EndToEnd` (file staged exactly there, found), `TestRasBreachRun_MissingFile` (empty `MODEL_DIR` → error) |
| Missing results file → `Run()` returns the open error | `TestRasBreachRun_MissingFile` |
| Attribute fallback action→payload for `modelPrefix`/`plan` | `TestRasBreachRun_EndToEnd` (attributes at payload level only) |
| `Put` writes the marshaled accumulator to the FS store at `Paths["extract"]` | `TestRasBreachRun_EndToEnd` (file exists, correct top-level key, 2 records) |
| `GetStringOrFail` `log.Fatalf` on missing `outputDataSource` | **GAP — untestable by assertion** (process exit, W2). Documented; do not write a test that expects a returned error. |
| Accumulator not reset after `Put` (differs from `ras-extract`) | `TestRasBreachRun_EndToEnd` (asserts it is **not** empty post-`Put`) |

No uncovered concern except the two flagged gaps, both documented as
intentional.

---

## cc-go-sdk construction note (verified against the pinned version)

`go.mod` pins `cc-go-sdk v0.0.0-20261201142047-7fa12ab571fd`; the `replace`
directive is **commented out**, so no local SDK checkout is needed.

- **API classification (Step 5):** the action calls **only** `a.Action.Put` —
  a **store-backed** write (`IOManager.Put` → `GetOutputDataSource` →
  `GetStore` → `store.Session.(StoreWriter).Put`). It calls **no** `Get*`
  lookup-only API. Therefore the GENERAL.md §4 "no session" recipe is
  **insufficient**: the payload's `FS` store must be **connected** via
  `cc.ConnectStores(&payload.Stores)` (exported in the pinned SDK — verified
  present) so `Session` is a `StoreWriter`. `cc.RegisterStoreTypes()` must be
  called first (the test bypasses `InitPluginManager`, which normally calls
  it).
- `cc.Payload` is built **in-memory** (no JSON fixture): `Attributes`,
  `Stores` (one `FS` with `Parameters["root"] = storeRoot`), `Outputs` (name
  `breachout`, `Paths["extract"] = "extract/ras-breach.json"`), `Actions`
  (one `ras-breach-extract` with `Attributes = {"outputDataSource":
  "breachout"}`).
- `pm := &cc.PluginManager{Payload: payload}`; `pm.IOManager.SetParent(&pm.
  IOManager)`; per action `pm.Actions[i].IOManager.SetParent(&pm.IOManager)`;
  **`pm.EventIdentifier = "ev-123"`** set directly (bypasses
  `InitPluginManager`'s `CC_EVENT_IDENTIFIER` read).
- `a.Action.Put` resolves through the **action's** `IOManager` with fallback
  to the parent, so the `Outputs`/`Stores` can live at payload level and still
  be found (the existing `ras-extract` payload keeps them at payload level and
  it works).
- **No `CC_*` env vars are needed** at all (no `InitPluginManager`, no
  `CcStore`). The test sets no env vars — `EventIdentifier` and the store root
  are set in-memory.

---

## Appendix A — self-contained implementation notes

*Functions under test (signatures, verified from source):*
- `(a *RasBreachExtractAction) Run() error` — adapter; needs a wired
  `cc.PluginManager` (above) and a file at
  `actions.MODEL_DIR + "/<prefix>.p<plan>.tmp.hdf"`.
- `(writer JsonBreachDataExtractWriter) Write(recs []BreachRecord) error` —
  value receiver; always returns `nil`; writes to the package global
  `writerAccumulator` under key `writer.blockname` (`"breach_records"` in
  `Run()`).
- `breachRecordsToJsonAccumulatorMap(recs []BreachRecord) []map[string]any` —
  unexported; same-package test can call it.
- `GetBreachRecord(event, flowarea2d, connectionname string, bd *BreachData)
  BreachRecord` — exported (in `ras-breach-extract.go`); pure.
- `breachAtTimeIndex(bd *BreachData) int` — unexported.
- `getThresholdDuration(data []float32, time []float64, threshold float32)
  float64` — unexported.
- `Max[T Number](t []T) T` — exported generic.
- `(bd *BreachData) ColumnIndexMap() map[string]int` — exported method.

*`BreachData` literal (test input):* all fields except `fields` are exported;
`fields [][]string` is unexported but settable from `package hdf`. Construct
as in Setup above.

*`writerAccumulator` access:* `writerAccumulator.Data["breach_records"]` is
`[]map[string]any`; each element is `{datasetName: RasExtractorOutputBlock
[float32]}`. The `blockFor[T](t, blockName, datasetName)` helper in
`ras-extractor_test.go` works as-is (it type-asserts to
`RasExtractorOutputBlock[T]`).

*`resetAccumulator`, `setModelDir`, `accumulatorJson`, `floatClose`,
`toFloat`, `keys`, `topKeys`* — all already exist in
`ras-extractor_test.go` (same package); **reuse them**, do not redefine
(redefinition fails to compile).

*`copyFile(src, dest string) error`* — already exists in
`ras-extract-action_test.go` (same package); reuse.

*JSON assertion pattern (end-to-end):*
```go
b, err := os.ReadFile(filepath.Join(storeRoot, "extract", "ras-breach.json"))
var top map[string]json.RawMessage
json.Unmarshal(b, &top)
raw, ok := top["breach_records"]
var arr []map[string]map[string]json.RawMessage  // {saconn: {dataset, record}}
json.Unmarshal(raw, &arr)
```
then for each element pull `rec["record"]`, unmarshal to
`map[string]json.RawMessage`, and compare fields (`float64` via
`json.Unmarshal` into a `float64`; `null` → `nil` in the map — assert by
unmarshaling into `any` and checking for `nil`).

*Build tags & file header:*
- `ras-breach-action_unit_test.go` — `//go:build unit`, `package hdf` — the
  logic tests + `TestRasBreachRun_MissingFile`.
- `ras-breach-action_fixture_test.go` — `//go:build fixture`, `package hdf` —
  `TestRasBreachRun_EndToEnd` and `buildSyntheticBreachHdf`.
- (Keeping them in one file with no build tag also works for local dev, but the
  split matches the tier table and CI: `go test -tags unit` runs the fast
  suite, `go test -tags fixture` runs the end-to-end.)

*Minimal skeleton:*
```go
//go:build unit
package hdf

import (
    "math"
    "testing"
)

func synBreachDataC1() *BreachData { /* TimeInDays [0,1,2,3,4]; 8 cols per Fixtures */ }

func TestBreachAtTimeIndex_Breached(t *testing.T) {
    if got := breachAtTimeIndex(synBreachDataC1()); got != 1 { t.Fatalf("= %d, want 1", got) }
}

func TestGetBreachRecord_Breached(t *testing.T) {
    br := GetBreachRecord("ev-123", "FA1", "C1", synBreachDataC1())
    // assert all 13 fields against the golden (Fixtures table)
    if !br.Breached || br.BreachIndex != 1 || br.MaxHW != 14 || br.MaxFlow != 40 ||
        br.HWAtBreach != 11 || br.TWAtBreach != 6 {
        t.Fatalf("bad record: %+v", br)
    }
    if br.BreachProgressionDuration != 1.0 { t.Fatalf("duration = %v", br.BreachProgressionDuration) }
}

func TestBreachRecordsToJSONAccumulatorMap_NaNSafe(t *testing.T) {
    rec := BreachRecord{Event: "e", FlowArea2D: "FA1", SaConn: "C2",
        Breached: false, BreachStartTime: float32(math.NaN()), BreachIndex: -1,
        MaxHW: 0, MaxTW: 0, MaxFlow: 0, MaxBottomWidth: 0,
        BreachProgressionDuration: 1.0,
        HWAtBreach: float32(math.NaN()), TWAtBreach: float32(math.NaN())}
    maps := breachRecordsToJsonAccumulatorMap([]BreachRecord{rec})
    if maps[0]["HWAtBreach"] != nil || maps[0]["TWAtBreach"] != nil || maps[0]["BreachStartTime"] != nil {
        t.Fatalf("expected nil for NaN fields: %v", maps[0])
    }
}

func TestJsonBreachDataExtractWriter_Write(t *testing.T) {
    resetAccumulator(t)
    w := JsonBreachDataExtractWriter{blockname: "breach_records"}
    recs := []BreachRecord{ /* C1 + C2 records */ }
    if err := w.Write(recs); err != nil { t.Fatalf("Write: %v", err) }
    entries := writerAccumulator.Data["breach_records"]
    if len(entries) != 2 { t.Fatalf("got %d entries, want 2", len(entries)) }
    block := blockFor[float32](t, "breach_records", "C1")
    want := "/Results/Unsteady/Output/Output Blocks/Base Output/Unsteady Time Series/2D Flow Areas/C1/2D Hyd Conn"
    if block.Dataset != want { t.Fatalf("Dataset = %q", block.Dataset) }
}

func TestRasBreachRun_MissingFile(t *testing.T) {
    resetAccumulator(t)
    setModelDir(t, t.TempDir()) // no file staged
    runner := buildBreachRunner(t, t.TempDir()) // in-memory payload, payload-level modelPrefix/plan
    if err := runner.Run(); err == nil { t.Fatal("expected an error for a missing results file") }
}
```
```go
//go:build fixture
package hdf

func buildSyntheticBreachHdf(t *testing.T, path string) { /* go-hdf5, per Fixtures */ }

func TestRasBreachRun_EndToEnd(t *testing.T) {
    resetAccumulator(t)
    syn := filepath.Join(t.TempDir(), "syn.hdf")
    buildSyntheticBreachHdf(t, syn)
    modelDir := t.TempDir()
    copyFile(syn, filepath.Join(modelDir, "synthetic.p01.tmp.hdf"))
    setModelDir(t, modelDir)

    storeRoot := t.TempDir()
    runner := buildBreachRunner(t, storeRoot)
    if err := runner.Run(); err != nil { t.Fatalf("Run: %v", err) }

    b, _ := os.ReadFile(filepath.Join(storeRoot, "extract", "ras-breach.json"))
    // assert top["breach_records"] is a 2-element array; C1 record fields; C2 nulls
}

// buildBreachRunner builds an in-memory cc.Payload (attributes modelPrefix
// "synthetic"/plan "01" at payload level; one FS store rooted at storeRoot;
// one output DataSource "breachout" with Paths["extract"]; one action
// "ras-breach-extract" with Attributes {"outputDataSource": "breachout"}),
// connects stores, wires the PluginManager, sets EventIdentifier "ev-123",
// and returns *RasBreachExtractAction.
func buildBreachRunner(t *testing.T, storeRoot string) *RasBreachExtractAction { /* … */ }
```

*What the implementer does NOT need to read:* the rest of `internal/actions/`,
`ras/`, other test files (except to **reuse** the helpers named above), the
cc-go-sdk internals (the construction + wrinkle are stated above), and
`ras-breach-extract.go` beyond the signatures listed here. The only production
file to read is `internal/actions/extract/hdf/ras-breach-action.go`.

---

## Appendix B — verified dependency API surface (pinned `go.mod`)

*`cc-go-sdk v0.0.0-20261201142047-7fa12ab571fd`* (read in `go env GOMODCACHE`):
- `type Payload struct { IOManager; … }` — `IOManager` (embedded) holds
  `Attributes PayloadAttributes`, `Stores []DataStore`, `Inputs`,
  `Outputs []DataSource`; `Actions []Action` is on `Payload` directly.
  `Action` embeds its own `IOManager` plus `Type`, `Description`, `Name`.
- `PayloadAttributes` = `map[string]any`; `GetString(name) (string, error)`;
  `GetStringOrFail(name) string` — **`log.Fatalf` on error** (verified
  `payload-attributes.go:130`).
- `type ActionRunnerBase struct { ActionName string; ContinueOnError bool;
  PluginManager *PluginManager; Action Action }`.
- `type PluginManager struct { EventIdentifier string; ccStore CcStore;
  Logger *CcLogger; Payload }` — `EventIdentifier` is a plain settable field.
- `func (im *IOManager) SetParent(iom *IOManager)`;
  `func (im *IOManager) Put(input PutOpInput) (int, error)` — resolves the
  output DataSource, then the store, then requires
  `store.Session.(StoreWriter)`; `PutOpInput{ SrcReader io.Reader;
  DataSourceOpInput }`, `DataSourceOpInput{ DataSource *DataSource;
  DataSourceName, PathKey, DataPathKey string; TemplateVars map[string]string }`.
- `func (a Action) Put(input PutOpInput) (int, error)` — delegates to
  `a.IOManager.Put` (so the action's `IOManager` needs its parent set).
- `func ConnectStores(stores *[]DataStore) error` — **exported** (verified
  present in `pluginmanager.go`); instantiates each store type from
  `DataStoreTypeRegistry` and assigns `Session` for `ConnectionDataStore`s.
- `func RegisterStoreTypes()` — registers the built-in store types (including
  `FS`); call before `ConnectStores` when bypassing `InitPluginManager`.
- `DataStore` struct: `Name`, `StoreType`, `Profile`, `Parameters map[string]
  any`, `Session any`. For `FS`, `Parameters["root"]` is the only thing
  `Connect` reads (env-free).
- `DataSource` struct: `Name`, `StoreName`, `Paths map[string]string`,
  `DataPaths map[string]string`.

*`go-hdf5 v0.0.0-20261118183623-c59d15dfc32d`* (for
`buildSyntheticBreachHdf`):
- `f, err := hdf5.CreateFile(path, hdf5.F_ACC_TRUNC)`; `f.Close()`.
- `f.CreateGroup("/a/b/c")` — creates intermediate groups in one call.
- `dspace, err := hdf5.CreateSimpleDataspace([]uint{5}, []uint{5})` (1-D) or
  `[]uint{5, 8}` (2-D).
- `ds, err := f.CreateDataset("name", hdf5.T_NATIVE_DOUBLE, dspace)` /
  `hdf5.T_NATIVE_FLOAT` (float32); `ds.Write(&flatSlice)` where the slice is
  row-major of length `rows*cols`.
- Attributes: `ds.SetAttribute(name, value)` — for a string, pass the string;
  for float32, pass a `float32` (use `math.NaN()`); for the 2-D fixed-string
  `Variable_Unit`, pass a `[][]string` with uniform inner length (this is what
  `hdf5.Attribute.ReadFixedStringArray` on the read side expects). If the
  write binding rejects `[][]string`, fall back to a committed attribute
  template (see Synthetic data).
- Reading back for verification (optional): `util.NewHdfDataset(path,
  util.HdfReadOptions{Dtype: reflect.Float32, File: f, ReadOnCreate: true})`
  → `ds.Cols()`, `ds.ReadColumn(c, &col)` — the same API the production
  `readBreachData` uses, so a round-trip check in the test is faithful.

*`filesapi`* (pinned `v0.0.0-20261130161313-bfc7b3fffd15`): the `FS`/BlockFS
store's `PutObject` does **not** create parent directories for a reader source
— pre-create `storeRoot/extract` (done in `buildBreachRunner`). (Same note the
existing `ras-extract-action_test.go` carries.)
