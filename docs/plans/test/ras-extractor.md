# Test plan — `ras-extractor_test.go`

> **Read `docs/plans/test/GENERAL.md` first.** It holds the shared context this
> plan assumes: the testing tiers, the `testdata/` convention, the cc-go-sdk
> `PluginManager` construction (including the exported `cc.ConnectStores` and the
> `go.mod` `replace` policy), the test-data spec, and the CI/env setup. This file
> is self-contained for everything *specific* to the ras-extractor test.

- **Test file:** `actions/extract/hdf/ras-extractor_test.go` — **replace**
  (exists; currently a partial rewrite that mixes an untagged "original style"
  test reading a hardcoded absolute path with "new style" tests that use
  `internal/testutil` — see "What to remove from the existing file" below).
- **Package:** `package hdf` (same package as the production code — required,
  because `writerAccumulator`, `flattenArray`, `columnMax`, `columnMin`,
  `isValueNaN`, and `toSlice` are unexported).
- **Production file under test:** `actions/extract/hdf/ras-extractor.go` (the
  *only* production file the implementer needs to read, in addition to this plan
> and `GENERAL.md`). The adapter `RasExtractAction.Run` lives in
> `ras-extract-action.go` and the writers in `ras-extractor-writers.go`; their
> relevant surface is reproduced in the Appendix so the implementer does not
> need to open them either.
- **Fixtures:** `actions/extract/hdf/testdata/src.hdf` (**already in place** — a
  604 KB slim extract of `testData/Duwamish_17110013.p01.hdf`); the payload
  `testData/actions/extract/ras-extract/payload` (exists).

---

## 1. What to remove from the existing test file

The current `ras-extractor_test.go` keeps an "original style" test that must go:

- **`TestRasHdfFile`** (`const TestRasHdfFile =
  "/workspaces/ras-runner/testData/Duwamish_17110013.p01.hdf"`) — a hardcoded
  machine-specific absolute path. Delete the const.
- **`TestReadBcLinePeak`** — calls `actions.InitLogger()` (dragging the whole
  `ras-runner/actions` package import into the test) and reads the 502 MB file
  from that absolute path. It has no build tag, so it runs under a bare
  `go test ./...` on a box that lacks the file and fails. Replace it with the
  tagged tests below, all driven through `testutil` (`GENERAL.md` Change B) so a
  missing fixture is a skip, not a failure.

Everything under the `/////NEW STYLE TEST///////` banner in the current file is
the seed for this plan; the new file keeps that structure (fixture const,
`duwamishPath` helper, `resetAccumulator`, `accumulatorJson`) and extends it.
`copyFile` already exists in the sibling `ras-extract-action_test.go` — reuse it,
do not redefine it.

---

## 2. How the extractor works (verified from source)

`ras-extractor.go` has **no cc-go-sdk dependency**. It is a pure HDF5 read layer
with three entry points plus one action adapter in a sibling file.

### 2.1 Entry points (all in `ras-extractor.go`)

- **`DataExtract[T RasExtractDataTypes](input RasExtractInput, filepath string) error`**
  (exported). Two modes:
  - `input.GroupPath != ""` → enumerate the group's member *names* via
    `extractor.GroupMembers`, filter each name through `MatchPattern` then
    `ExcludePattern` (both plain `regexp.MustCompile(...).MatchString` —
    unanchored), build `dataset = GroupPath + "/" + name (+ "/" + GroupSuffix)`
    for each survivor, and run `RunExtract` on each. A **missing group** returns
    the wrapped error `"unable to read hdf5 group objects: %s"`.
  - `input.GroupPath == ""` → `datasets = []string{input.DataPath}` (single
    dataset mode).
  - **Per-dataset failures do not abort the loop.** Each `RunExtract` error is
    collected into `extractErrors` and logged via `slog.Error`; the function
    returns the container, whose `Error()` is always
    `"one or more errors occurred during extraction"`. The implementer asserts
    on this container with `errors.As` and inspects `Unwrap()` (see §6,
    `TestDatasetExtract_MissingDataset`).
  - Note the group-mode filter: when *both* patterns are set, `include` is set
    by `match` and then **overwritten** by `exclude` (`include = !exclude.Match`),
    so with both patterns present only `exclude` is effective. The tests use the
    patterns separately; this quirk is not tested (it is production behavior,
    not a test concern).
- **`AttributeExtract(input AttributeExtractInput, filepath string) error`**
  (exported). Opens the group at `input.AttributePath` with `rer.f.OpenGroup`,
  reads each name in `input.AttributeNames` **only if `group.AttributeExists`**
  (missing names are silently skipped — no error), coerces NaN floats to `nil`,
  and writes the `map[string]any` through `NewJsonAttributeExtractor` into the
  block under the key `"attributes"`. A missing group path returns the raw
  `OpenGroup` error (no wrapper).
- **`NewRasExtractor[T](filepath string) (*RasExtractor[T], error)`** (exported)
  → `util.OpenFile`; **`Close()`**; **`GroupMembers(groupPath string)
  ([]string, error)`** (a missing group yields the wrapped error
  `"unable to read the hdf group '%s': %s"` — distinct from `DataExtract`'s
  wrap, because `GroupMembers` wraps at the `NewHdfGroup` call site).

### 2.2 `RunExtract` internals (the read path)

`RunExtract` → `columnNamesPreprocessor` → `RasExtractorReader[T].Read` →
`getWriter[T](input.WriterType, input.WriteBlockName)` → `writer.Write`.

- **`columnNamesPreprocessor`:** only acts when `input.ColNamesDataset != ""`:
  reads the dataset's dtype metadata (`utils.GetAttrMetadata` → `AttrSize`),
  re-reads it as `RasExtractorReader[string]` with `StringSizes: [AttrSize]`,
  sets `input.Colnames = flattenArray(cols, 0)` and clears
  `input.ColNamesDataset`. `flattenArray` picks **column 0** of the 2-D
  `[][]string` (a 1-D `{N}` string dataset reads back as `N` rows × 1 col, so
  column 0 is the name).
- **`Read` → `ReadArray`:** `util.NewHdfDataset(input.DataPath,
  util.HdfReadOptions{Dtype: reflect.TypeFor[T]().Kind(), Strsizes, File,
  ReadOnCreate: true})` then `toSlice[T]`, which loops `ReadRow` into a fresh
  `[]T{}` per row (the `go-hdf5` row reader allocates the destination to the
  dataset's column count — no pre-allocation needed here; that gotcha applies to
  the *golden-value* reads, see Appendix). If `len(data) > 0` it stores
  `data` and, for each `pp` in `input.Postprocess`, computes the per-column
  `"max"`/`"min"` into `output.summaries[pp]` (unknown `pp` values produce an
  all-zero summary slice — silently).
- **`getWriter`:** only `ConsoleWriter` (`"console"`) and `JsonWriter`
  (`"json"`) are wired; anything else → `fmt.Errorf("invalid writer type: %s",
  writertype)`.

### 2.3 Writers and the global accumulator (`ras-extractor-writers.go`)

- Package-level **`var writerAccumulator writerAccumulatorImpl = ...`** with
  `Data map[string][]map[string]any` guarded by a mutex; `Add(blockName,
  datasetName, values)` appends `{datasetName: values}`; `New(blockName, data)`
  **replaces** the whole block; `Reset()` re-creates the map. **Every test must
  call `resetAccumulator(t)` first** (it also `t.Cleanup`s) — `GENERAL.md`
  Change C.
- **JSON data writer:** builds
  `RasExtractorOutputBlock[T]{Dataset: input.DataPath, Columns: input.Colnames,
  Data: data (only if WriteData), Summaries: (only if WriteSummary)}` — NaN
  floats are nulled in both `Data` (via `NaNSafeMatrix.MarshalJSON`) and
  `Summaries` — and `writerAccumulator.Add(blockName, path.Base(DataPath),
  block)`. So the accumulator key is the **dataset base name** (e.g. `"Time"`,
  `"S_GRN10"`), while `block.Dataset` is the **full path**.
- **JSON attribute writer:** `writerAccumulator.New(blockName, [{
  "attributes": RasExtractorOutputBlock[float32]{Dataset: attributePath,
  Record: vals}}])` — note `New` (replace, not append) and the key
  `"attributes"`.
- **Console writer:** prints to STDOUT only, adds nothing to the accumulator.
  Console-mode tests therefore assert on the return error and (for group mode)
  the accumulator side effects of *other* writers, not on stdout.

### 2.4 The adapter — `RasExtractAction.Run` (`ras-extract-action.go`)

Registered as `"ras-extract"` in `init()`. Control flow:

1. `modelPrefix` = action attr `"modelPrefix"`, else **payload-level**
   `a.PluginManager.Attributes.GetStringOrFail("modelPrefix")`; same for
   `"plan"`. (`GetStringOrFail` **`log.Fatalf`s** if the attribute is missing at
   the level it reads — so the payload must carry both, or the test must set
   them at the action level. The shipped payload has them at the payload level.)
2. `modelResultsPath = fmt.Sprintf("%s/%s.p%s.tmp.hdf", actions.MODEL_DIR,
   modelPrefix, plan)` — the file is opened **directly from disk** under
   `MODEL_DIR`; **no input data source, no store, no `Paths["hdf"]` read at
   all.** `MODEL_DIR` is env-overridable (`GENERAL.md` Change A, already
   implemented in `actions/actions-root.go`): the test stages the fixture as
   `<tmp>/Duwamish_17110013.p01.tmp.hdf` and `t.Setenv("MODEL_DIR", tmp)`.
3. Attribute inventory (all read via `a.Action.Attributes.*`; exact
   defaults/requiredness):

   | attribute | accessor | required? | default / notes |
   |---|---|---|---|
   | `modelPrefix` | `GetString` → payload `GetStringOrFail` fallback | required | file prefix |
   | `plan` | `GetString` → payload `GetStringOrFail` fallback | required | e.g. `"01"` |
   | `block-name` | `GetStringOrDefault` | optional | `"data"` |
   | `colnames` | `GetStringSlice` | optional | nil on error (logged, not fatal) |
   | `postprocess` | `GetStringSlice` | optional | nil on error |
   | `stringsizes` | `GetIntSlice` | optional | nil on error |
   | `datapath` | `GetStringOrDefault` | optional | `""` |
   | `attributes` | `GetBooleanOrDefault` | optional | `false` — selects attribute mode |
   | `grouppath` | `GetStringOrDefault` | optional | `""` |
   | `groupsuffix` | `GetStringOrDefault` | optional | `""` |
   | `match` | `GetStringOrDefault` | optional | `""` |
   | `exclude` | `GetStringOrDefault` | optional | `""` |
   | `coldata` | `GetStringOrDefault` | optional | `""` (ColNamesDataset) |
   | `writedata` | `GetBooleanOrDefault` | optional | `false` |
   | `writesummary` | `GetBooleanOrDefault` | optional | `false` |
   | `outputformat` | `GetStringOrDefault` | optional | `"console"` |
   | `accumulate-results` | `GetBooleanOrDefault` | optional | `false` |
   | `attributepath` | `GetString` | **deprecated** | if present, `Run` prints it and **returns `nil` immediately** (the `return err` with `err == nil`). Do not use. |
   | `datatype` | `GetStringOrFail` | required in data mode | **`log.Fatalf`** if missing; must be in `dataTypeMap` |
   | `outputDataSource` | `GetStringOrFail` | required unless `accumulate-results` | **`log.Fatalf`** if missing and not accumulating |

4. **`attributes: true`** branch → `AttributeExtract` with
   `AttributePath = datapath`, `AttributeNames = colnames`.
5. **else** (data mode): `dataType := GetStringOrFail("datatype")`;
   `dt, ok = dataTypeMap[dataType]`; `!ok` → **`fmt.Errorf("invalid data type: %s",
   dataType)`** (returned, not fatal). `dataTypeMap` =
   `{"float32": reflect.Float32, "float64": reflect.Float64, "int32":
   reflect.Int32, "int64": reflect.Int64, "string": reflect.String}`. Then a
   `switch dt` dispatches to `DataExtract[float32|float64|int|int8|int16|int32|
   int64]` — **`string` is mapped by `dataTypeMap` but has no case in the
   switch, so `datatype: "string"` runs zero extractions and returns `nil`.**
   (Production quirk; the string coverage lives in the `unit`
   `DataExtract[string]` tests, not in the adapter.)
6. **Post-extraction:** if `accumulate-results` is true → return `nil` (nothing
   is written; the accumulator keeps the data). Otherwise `json.Marshal` the
   accumulator, `a.Action.Put(cc.PutOpInput{SrcReader: bytes.NewReader(json),
   DataSourceOpInput{DataSourceName: outputDataSource, PathKey: "extract"}})`,
   then **`writerAccumulator.Reset()`** — so after a non-accumulating run the
   accumulator is empty again and the assertion target is the file the `Put`
   wrote.

### 2.5 Branch / error-string table (Step 4)

| # | Condition | Exact observable | Test |
|---|---|---|---|
| E1 | `DataExtract`, `GroupPath` points at a missing group | `DataExtract` error **contains** `"unable to read hdf5 group objects"` | `TestDatasetExtract_MissingGroup` |
| E2 | `DataExtract`, single `DataPath` missing (or group member missing) | returned `*extractErrors`; `err.Error()` == `"one or more errors occurred during extraction"`; `errors.As` + `Unwrap()` gives ≥1 per-dataset error | `TestDatasetExtract_MissingDataset` |
| E3 | `RunExtract` with `WriterType` not console/json (e.g. `"csv"`) | error **contains** `"invalid writer type: csv"` | `TestRunExtract_InvalidWriterType` |
| E4 | `AttributeExtract`, missing attribute name in the list | no error; the name is **absent** from `Record` | `TestAttributeExtract_MissingName` |
| E5 | `AttributeExtract`, NaN float attribute | value stored as `nil` in `Record` | `TestAttributeExtract_NaN` |
| E6 | `Attributes`/`AttributeExtract` on a missing group path | `OpenGroup` error (non-nil, no wrapper) | `TestAttributeExtract_MissingGroup` |
| E7 | `RasExtractAction.Run`, data mode, `datatype` not in `dataTypeMap` | error **contains** `"invalid data type: float16"` (no extraction, no Put) | `TestRasExtractRun_InvalidDataType` |
| E8 | `RasExtractAction.Run`, missing `MODEL_DIR/<prefix>.p<plan>.tmp.hdf` | `DataExtract`/`AttributeExtract` open error (non-nil) | `TestRasExtractRun_MissingFile` |
| E9 | `RasExtractAction.Run`, `accumulate-results: true` | `Run` returns `nil`; accumulator **retains** the data; no file written | `TestRasExtractRun_AccumulateOnly` |

---

## 3. Testing strategy — logic/adapter split

- **Pure logic → `unit`.** `DataExtract[T]`, `AttributeExtract`, and the
  unexported helpers (`flattenArray`, `columnMax`, `columnMin`, `isValueNaN`)
  take a plain file path and plain arguments; **none touches cc-go-sdk**. They
  are called directly. They need the HDF5 C library (rides on the `hdf5-base`
  CI image) and the `src.hdf` fixture (skip via `testutil.SkipIfNoFile` when
  absent — so they also run, as skips, in `fixture`-tagged CI).
- **Adapter → `fixture`.** `RasExtractAction.Run` is the only piece that wires
  in the SDK (`a.Action.Put` is store-backed — see §5). It gets a small number
  of tests scoped to *wiring* concerns: attribute parsing, mode dispatch,
  `MODEL_DIR` file resolution, the accumulate-vs-Put split, and the
  invalid-`datatype` guard. **The adapter tests do not re-assert extracted
  values** — that is the `unit` layer's job; they assert `Run() == nil`, the
  presence/shape of the written JSON (top-level keys only), and the accumulator
  state.
- **No production refactor is needed.** The logic is already isolated behind
  the exported `DataExtract`/`AttributeExtract`; the unexported helpers are
  reachable because the test file is `package hdf`.
- The existing `ras-extract-action_test.go` (fully commented-out
  `TestRasExtractActionRun`) is **out of scope** for this plan — it targets the
  adapter with a different (store-session) construction and stays as-is. The
  adapter tests here live in `ras-extractor_test.go` per the header above.

## 4. Tier / tag split

| Tests | Tag | Env / data needed |
|---|---|---|
| all `DataExtract`/`AttributeExtract`/helper tests + the `RasExtractAction.Run` tests | `unit` | HDF5 C library; `src.hdf` fixture (skip if absent); `t.Setenv("MODEL_DIR", …)`; for the `Put`-based adapter test, a local `FS` store in the payload (no `CC_*` env) |

> Rationale: the adapter test needs no real CC env — the payload carries its own
> `FS` (BlockFS) store and `cc.ConnectStores` is env-free for it (Appendix). A
> single `unit` tag keeps `go test -tags unit ./...` (the CI unit job) covering
> everything, with the fixture-guarded skip keeping it green when `src.hdf` is
> absent. No `fixture`/`integration`/`e2e` tests are required for this plan.

## 5. Fixtures (concrete)

### 5.1 `actions/extract/hdf/testdata/src.hdf` — **already in place** (604 KB)

Slim extract of `testData/Duwamish_17110013.p01.hdf` (exact group/dataset paths
preserved). Verified contents (via `h5dump`/`h5ls`):

Root group `/` attributes: `File Type` = `"HEC-RAS Results"` (string),
`File Version` = `"HEC-RAS 6.6 September 2024"` (string), `Projection`, `Units
System` = `"US Customary"`.

- `Event Conditions/Meteorology/Precipitation/2D Flow Areas/Perimeter 1/Cell
  Indexes` — **int32, {89948}**; row 0 = `1, 2, 37, 38, 1, 2, 37, 38, …`
  (repeating 4-tuple).
- `Results/Unsteady/Output/Output Blocks/Base Output/Unsteady Time Series/Boundary
  Conditions` — group of 42 float32 datasets:
  - **14 two-column series `{1441, 2}`** (stage, flow): `HHRes_Outlet_DS`,
    `HHRes_Outlet_US`, `PugetSound_Ocean_Boundary`, `S_BIGSOOS10`, `S_GRN10`,
    `S_GRN20`, `S_GRN30`, `S_GRN40`, `S_GRN50`, `S_GRN60`, `S_GRN70`, `S_LOC10`,
    `S_MILL_CK`, `S_NEWAUKUM10`, `S_SPRINGBROOK`, `WatershedOutflow_LakeWash`,
    `WatershedOutflow_NE`, `WatershedOutflow_South` (18 names listed; 14 are the
    2-col series — assert on the ones named below, not the count).
  - **24 per-face/per-cell datasets**, float32, each with a name containing
    `Flow per Face`, `Stage per Face`, or `Flow per Cell` (e.g. `S_GRN10 - Flow
    per Cell` {1441,1}, `PugetSound_Ocean_Boundary - Stage per Face` {1441,21}).
- `…/Unsteady Time Series/Reference Lines/Name` — **fixed-length string(36),
  {15}**; row 0 = `"200thStreet_line|Perimeter 1        "` (space-padded),
  row 14 = `"Tukwila_line|Perimeter 1                  "`.
- `…/Unsteady Time Series/Time` — **float64, {1441}**; `Time[0] = 0`,
  `Time[1] = 0.0104167`, last row = `15`.
- `Results/Unsteady/Summary` — group with scalar attributes: `Solution` =
  `"Unsteady Finished Successfully"` (string), `Maximum number of cores` = `4`
  (**int32** → `int` in Go), `Maximum WSEL Error` = `0` (float32), `Computation
  Time DSS` = `"00:00:00"`, `Time Solution Went Unstable` = **NaN float32**
  (→ `nil` via the NaN guard), `Time Stamp Solution Went Unstable` = `"Not
  Applicable"`.

> **Non-tautology note.** The group-extraction tests assert *per-dataset* max
> values against goldens computed independently of the extractor (read the
> dataset directly with `go-hdf5` in the test, or hard-code the verified values
> below). The strongest concrete row: `S_GRN10` (2-col, 1441 rows) — col0
> (stage) max ≈ **9.0240** (range 9.01998–9.02399), col1 (flow) max ≈
> **116.625** (range 13.8858–116.6249). An extractor that returned col0's max
> in the col1 slot, or a zero-filled summary, would fail the assertion.

### 5.2 `testData/actions/extract/ras-extract/payload` — exists, used with 2 in-memory edits

Existing `cc.Payload` JSON (see Appendix B). For the `Run()` adapter tests, load
it and edit **in memory** (no file changes):

1. `stores[0].params.root` → `t.TempDir()` (the FS store root; `Put` writes
   `<root>/extract/boundary-condition-peak.json`).
2. `actions[0].attributes` → replace with the per-test attribute set from §7.

`modelPrefix`/`plan` stay at the **payload level** (`"Duwamish_17110013"` /
`"01"`) — they are required by `GetStringOrFail` in the payload fallback.

## 6. Setup

Shared helpers (kept from the existing file, in `package hdf`):

```go
const srcHdfFixture = "src.hdf"

func duwamishPath(t *testing.T) string {          // fixture path; skip if absent
    testutil.SkipIfNoFile(t, srcHdfFixture)
    return testutil.FixturePath(t, srcHdfFixture)
}
func resetAccumulator(t *testing.T) {              // GENERAL.md Change C
    t.Helper()
    writerAccumulator.Reset()
    t.Cleanup(func() { writerAccumulator.Reset() })
}
func accumulatorJson(t *testing.T) string {        // for JSON-shape assertions
    t.Helper()
    b, err := json.Marshal(&writerAccumulator)
    if err != nil { t.Fatalf("marshal accumulator: %v", err) }
    return string(b)
}
```

- **`unit` direct tests:** `fpath := duwamishPath(t)`; call `DataExtract[T]` /
  `AttributeExtract` directly; assert on `writerAccumulator.Data[blockName]`
  (type-assert the value to `RasExtractorOutputBlock[T]`) or on returned
  errors. No `cc.PluginManager`, no env.
- **`MODEL_DIR` staging (adapter tests only):**
  ```go
  modelDir := t.TempDir()
  copyFile(duwamishPath(t), filepath.Join(modelDir, "Duwamish_17110013.p01.tmp.hdf"))
  t.Setenv("MODEL_DIR", modelDir)
  ```
  `copyFile` is the existing helper in `ras-extract-action_test.go`
  (`func copyFile(src, dest string) error`).
- **`cc.PluginManager` construction (adapter tests).** This action uses exactly
  two SDK surfaces:
  - `a.Action.Attributes` / `a.PluginManager.Attributes` — pure in-memory maps
    (no store, no session).
  - **`a.Action.Put` — store-backed.** It resolves the *output* data source
    `"extract"` → store `"data"` (an `FS`/BlockFS store) and calls
    `store.Session.(StoreWriter).Put(reader, path, datapath)`. So the store's
    `Session` **must be populated**. The GENERAL.md Section 4 recipe applies:
    load the payload from disk (no `CcStore`, no `InitPluginManager`, no
    `CC_*` env), set the store root to a temp dir, then
    `cc.RegisterStoreTypes()` + `cc.ConnectStores(&payload.Stores)` (env-free
    for `FS`), then wire the IOManagers:
    ```go
    pm := &cc.PluginManager{Payload: payload}
    pm.IOManager.SetParent(&pm.IOManager)
    for i := range pm.Actions { pm.Actions[i].IOManager.SetParent(&pm.IOManager) }
    runner := RasExtractAction{ActionRunnerBase: cc.ActionRunnerBase{
        ActionName: "ras-extract", Action: pm.Actions[0], PluginManager: pm,
    }}
    ```
    The `Put` writes `<storeRoot>/extract/boundary-condition-peak.json` (the
    payload's `outputs[0].paths.extract`); the test asserts that file exists
    and its top-level JSON keys are the block names.
- **Wrinkles (Step 6):**
  - **`writerAccumulator` global** — every test starts with `resetAccumulator(t)`;
    a non-accumulating `Run()` also resets it at the end, so adapter tests
    assert on the *written file*, not the accumulator (the accumulate-mode test
    is the exception: it asserts the accumulator is *not* reset).
  - **`MODEL_DIR` vs `ModelDir`** — the action reads the *package var*
    `actions.MODEL_DIR` (env-overridable, Change A), not a struct field. Stage
    the fixture accordingly.
  - **No raw `Paths[k]` read** — unlike column-to-bc, this action never touches
    an input data source; the HDF5 path is synthesized from `MODEL_DIR` +
    `modelPrefix` + `plan`. No absolute-path injection needed.
  - **`GetStringOrFail`/`log.Fatalf`** — `modelPrefix`, `plan`, `datatype`,
    `outputDataSource` are `log.Fatalf`-guarded, not returned errors. The
    happy-path payload must always carry them; the only *returned* error path
    in data mode is E7 (`invalid data type`). Do not write a "missing
    `datatype`" error-assertion test — it would `Fatalf` the whole test binary.

## 7. Test cases

### `unit` — pure logic (direct calls, `package hdf`)

*`DataExtract` — group mode:*
- **`TestDatasetExtractGroupFloat32`** — `GroupPath` = BC group, `Colnames:
  ["stage","flow"]`, `ExcludePattern: "Flow per Face|Stage per Face|Flow
  per Cell"`, `DataType: reflect.Float32`, `WriterType: ConsoleWriter`. Assert
  `DataExtract[float32]` returns `nil`. (Smoke: the group enumerates and every
  survivor dataset reads as float32 without error.)
- **`TestDatasetExtractGroupWithPostprocess`** — same group, `Postprocess:
  ["max"]`, `WriteSummary: true`, `WriterType: JsonWriter`, `WriteBlockName:
  "bcline_peak"`. Assert `writerAccumulator.Data["bcline_peak"]` has ≥1 entry;
  for every entry: the dataset key does **not** match the exclude regex; the
  value is `RasExtractorOutputBlock[float32]` with `Dataset == groupPath + "/"
  + key` and a non-empty `Summaries["max"]` of length == column count. **Gold
  assertion:** for the entry keyed `S_GRN10`, `Summaries["max"]` ≈
  `[9.0240, 116.625]` (within `1e-3` abs) — the non-tautology check.
- **`TestDatasetExtractGroupMatchPattern`** — `MatchPattern: "^S_GRN10$"`
  (no exclude), `JsonWriter`, `WriteBlockName: "match"`. Assert exactly **1**
  entry, keyed `S_GRN10`.
- **`TestDatasetExtractGroupWithSuffix`** — `GroupPath: "…/2D Flow Areas"`
  does not exist in `src.hdf`; instead exercise `GroupSuffix` against the BC
  group is not meaningful, so: use `GroupPath` = BC group and **no** suffix,
  but set `GroupSuffix: ""` and assert behavior is identical to the no-suffix
  case. *If a sub-grouped layout is ever added to the fixture, a dedicated
  suffix test belongs here; with the current flat fixture, `GroupSuffix`
  non-emptiness is only exercised implicitly.* (Flagged gap: `GroupSuffix`
  non-empty path has no fixture to drive — see verification matrix.)
- **`TestDatasetExtract_MissingGroup`** (E1) — `GroupPath:
  "/no/such/group"`. Assert the error **contains** `"unable to read hdf5 group
  objects"`.

*`DataExtract` — single-dataset mode:*
- **`TestDatasetExtractSingleFloat64`** — `DataPath: tsBase + "/Time"`,
  `DataType: reflect.Float64`, `JsonWriter`, `WriteBlockName: "time"`,
  `WriteData: true`. Assert 1 entry keyed `Time`; the block's `Data` has 1441
  rows; `Data[0][0] == 0` and the last row ≈ `15` (within `1e-6`); `Dataset ==`
  the full Time path.
- **`TestDatasetExtractSingleInt32`** — `DataPath: "Event Conditions/…/Perimeter
  1/Cell Indexes"`, `DataType: reflect.Int32`, `JsonWriter`, `WriteBlockName:
  "int32"`, `WriteData: true`. Assert 1 entry keyed `Cell Indexes`;
  `Data[0] == [1,2,37,38]` exactly (int32 → JSON numbers).
- **`TestDatasetExtractSingleString`** — `DataPath: tsBase + "/Reference
  Lines/Name"`, `DataType: reflect.String`, `JsonWriter`, `WriteBlockName:
  "refline-names"`, `WriteData: true`. Assert 1 entry keyed `Name`; `Data` has
  15 rows; `Data[0][0]` **trimmed** == `"200thStreet_line|Perimeter 1"` (the
  dataset is space-padded to 36 chars — the reader may or may not trim, so
  assert with `strings.TrimRight(s, " ")`).
- **`TestDatasetExtract_MissingDataset`** (E2) — `DataPath: "/no/such/dataset"`,
  `JsonWriter`, `WriteBlockName: "miss"`. `DataExtract` returns a non-nil
  error; `var ee *extractErrors; errors.As(err, &ee)`; `ee.Error() == "one or
  more errors occurred during extraction"`; `len(ee.Unwrap()) >= 1`.

*`RunExtract` writer guard:*
- **`TestRunExtract_InvalidWriterType`** (E3) — build `NewRasExtractor[float32]`
  on the fixture, call `RunExtract(RasExtractInput{DataPath: Time path,
  WriterType: "csv"})`. Assert error **contains** `"invalid writer type: csv"`.
  (Note: `RunExtract` reads before choosing the writer, so the dataset must
  exist; the writer error is the last step.)

*`AttributeExtract`:*
- **`TestAttributeExtractRootGroup`** — `AttributePath: "/"`,
  `AttributeNames: ["File Type","File Version"]`, `WriteBlockName: "file-attrs"`.
  Assert 1 entry; `entries[0]["attributes"]` is
  `RasExtractorOutputBlock[float32]` with `Dataset == "/"`; `Record["File
  Version"] == "HEC-RAS 6.6 September 2024"`; `Record["File Type"] ==
  "HEC-RAS Results"`.
- **`TestAttributeExtractSummaryGroup`** — `AttributePath:
  "/Results/Unsteady/Summary"`, `AttributeNames: ["Solution","Maximum number of
  cores","Time Solution Went Unstable"]`, `WriteBlockName: "summary-attrs"`.
  Assert `Record["Solution"] == "Unsteady Finished Successfully"`,
  `Record["Maximum number of cores"]` is an `int`/`int32` `== 4`, and
  `Record["Time Solution Went Unstable"] == nil` (NaN → nil, E5).
- **`TestAttributeExtract_MissingName`** (E4) — same group,
  `AttributeNames: ["Solution","No Such Attribute"]`. No error; `Record` has
  `Solution` but **not** `"No Such Attribute"`.
- **`TestAttributeExtract_MissingGroup`** (E6) — `AttributePath: "/no/such"`.
  Non-nil error (the raw `OpenGroup` error).

*Unexported helpers (pure, no fixture):*
- **`TestFlattenArray`** — `flattenArray([][]string{{"a","x"},{"b","y"}}, 0) ==
  ["a","b"]` (pins the column-0 pick used by `coldata`).
- **`TestColumnMaxMin`** — on `[][]float32{{1, 9}, {5, 2}, {3, 7}}`:
  `columnMax(_, 0) == 5`, `columnMin(_, 0) == 1`, `columnMax(_, 1) == 9`,
  `columnMin(_, 1) == 2`.
- **`TestIsValueNaN`** — `isValueNaN(reflect.ValueOf(float32(math.NaN())))`
  true; `isValueNaN(reflect.ValueOf(float64(1.0)))` false;
  `isValueNaN(reflect.ValueOf(int(3)))` false.

### `unit` — `RasExtractAction.Run` adapter (wiring only)

- **`TestRasExtractRun_PutToJsonStore`** — full wiring per §6: payload edits
  (root → temp store, action attrs = group-max config: `grouppath`,
  `exclude`, `colnames ["stage","flow"]`, `postprocess ["max"]`,
  `datatype "float32"`, `writesummary true`, `outputformat "json"`,
  `block-name "bcline_peak"`, `outputDataSource "extract"` — i.e. **no**
  `accumulate-results`), stage the fixture under `MODEL_DIR`, `ConnectStores`,
  build `pm`, `Run()`. Assert `Run() == nil`; `<storeRoot>/extract/
  boundary-condition-peak.json` exists; its top-level JSON object has key
  `"bcline_peak"` whose value is a non-empty array; `writerAccumulator.Data`
  is empty again (the post-Put `Reset`). **Do not assert per-dataset values**
  (unit's job).
- **`TestRasExtractRun_AccumulateOnly`** (E9) — same but `accumulate-results:
  true` (no `outputDataSource` attr). Assert `Run() == nil`, no file written
  under the store root, and `writerAccumulator.Data["bcline_peak"]` is
  non-empty (not reset).
- **`TestRasExtractRun_InvalidDataType`** (E7) — action attrs `datatype:
  "float16"`, `datapath: Time path`, `outputformat "console"` (no
  `outputDataSource` needed because the error is returned *before* the Put
  branch — `datatype` is validated in the data-mode branch and returned).
  Assert the error **contains** `"invalid data type: float16"`.
- **`TestRasExtractRun_MissingFile`** (E8) — valid attrs (dataset mode,
  `datatype "float64"`, `datapath: Time path`, `accumulate-results: true`) but
  do **not** stage the file under `MODEL_DIR` (point it at an empty temp dir).
  Assert `Run()` returns a non-nil error (the HDF5 open failure).
- **`TestRasExtractRun_AttributeMode`** — action attrs `attributes: true`,
  `datapath: "/Results/Unsteady/Summary"`, `colnames ["Solution"]`,
  `block-name "summary_attributes"`, `accumulate-results: true`. Assert
  `Run() == nil` and `writerAccumulator.Data["summary_attributes"][0]
  ["attributes"].(RasExtractorOutputBlock[float32]).Record["Solution"] ==
  "Unsteady Finished Successfully"` (one end-to-end attribute-mode wiring
  check; values are unit-covered, this pins the adapter's attribute branch).

## 8. Synthetic data

No synthetic HDF5 is required: every error path is reachable with the real
fixture and a bad *path* (E1/E2/E6/E8), a bad *writer type* (E3), a bad *data
type* (E7), or a genuinely-absent attribute name (E4) / genuinely-NaN
attribute (E5, `Time Solution Went Unstable` in `src.hdf`). Building files with
`go-hdf5` at test time is unnecessary and is deliberately not specified.

## 9. Verification matrix

| Concern | Caught by |
|---|---|
| Group enumeration + float32 read | `TestDatasetExtractGroupFloat32` |
| `Postprocess ["max"]` produces per-column summary | `TestDatasetExtractGroupWithPostprocess` |
| Summary value is the true per-column max (non-tautology) | `TestDatasetExtractGroupWithPostprocess` (`S_GRN10` goldens) |
| `ExcludePattern` filters per-face/per-cell datasets | `TestDatasetExtractGroupWithPostprocess` (regex check over all keys) |
| `MatchPattern` selects a single dataset | `TestDatasetExtractGroupMatchPattern` |
| `Dataset` field is the full path; key is the base name | `TestDatasetExtractGroupWithPostprocess` (`Dataset == group+"/"+key`) |
| Missing group → wrapped error | `TestDatasetExtract_MissingGroup` |
| Missing dataset → `extractErrors` container (not abort) | `TestDatasetExtract_MissingDataset` |
| float64 dataset decodes (Time, 1441 rows, endpoints) | `TestDatasetExtractSingleFloat64` |
| int32 dataset decodes exactly (Cell Indexes row 0) | `TestDatasetExtractSingleInt32` |
| string dataset decodes (Name, padded) | `TestDatasetExtractSingleString` |
| Invalid writer type error | `TestRunExtract_InvalidWriterType` |
| Attribute read, string + int32 values | `TestAttributeExtractRootGroup`, `TestAttributeExtractSummaryGroup` |
| NaN attribute → `nil` in record | `TestAttributeExtractSummaryGroup` |
| Missing attribute name silently skipped | `TestAttributeExtract_MissingName` |
| Missing group in attribute mode errors | `TestAttributeExtract_MissingGroup` |
| `flattenArray` column-0 pick | `TestFlattenArray` |
| `columnMax`/`columnMin` correctness | `TestColumnMaxMin` |
| `isValueNaN` kind handling | `TestIsValueNaN` |
| `coldata` → `Colnames` preprocessing (end-to-end) | **gap — see below** |
| Adapter: attribute parsing + mode dispatch + `MODEL_DIR` resolution | `TestRasExtractRun_PutToJsonStore` |
| Adapter: `Put` writes block JSON to the output store | `TestRasExtractRun_PutToJsonStore` (file exists, top-level key) |
| Adapter: post-Put `Reset` | `TestRasExtractRun_PutToJsonStore` (accumulator empty after) |
| Adapter: `accumulate-results` short-circuits the Put | `TestRasExtractRun_AccumulateOnly` |
| Adapter: `invalid data type` guard | `TestRasExtractRun_InvalidDataType` |
| Adapter: missing results file errors | `TestRasExtractRun_MissingFile` |
| Adapter: attribute-mode branch wiring | `TestRasExtractRun_AttributeMode` |
| `GroupSuffix` non-empty path | **gap** — `src.hdf` has no group whose datasets live in per-member subgroups; no fixture to drive it. Flagged, not covered. |
| `datatype: "string"` in the adapter switch (no case → no-op) | **gap (production quirk)** — covered at the unit level by `TestDatasetExtractSingleString`; the adapter no-op is not asserted. |

## 10. cc-go-sdk construction note

Verified against the pinned sources (go.mod `replace` →
`/workspaces/cc-go-sdk`, `go-hdf5 v0.0.0-20261118183623-c59d15dfc32d`,
`filesapi v0.0.0-20261019130306-86cdead80864`):

- **API class:** the adapter uses `a.Action.Put` — **store-backed** (needs a
  connected `Session` implementing `StoreWriter`), plus `Attributes` maps
  (pure). The GENERAL.md Section 4 recipe **applies in full**: disk-loaded
  payload, no `CcStore`/`InitPluginManager`/`CC_*` env, then
  `cc.RegisterStoreTypes()` + `cc.ConnectStores(&payload.Stores)` (exported,
  `pluginmanager.go:194`; env-free for the `FS`/BlockFS store — `Connect` reads
  `params.root` only, `file_datastore.go:76`), then `SetParent` wiring.
- **Wrinkle:** the output path is `<storeRoot>/extract/boundary-condition-peak.json`
  and the underlying `filesapi.BlockFS.PutObject` does `os.MkdirAll` only for
  the empty-`Data` case — for a reader source it `os.OpenFile(O_CREATE)`s the
  destination **without** creating parent dirs. **The test must
  `os.MkdirAll(filepath.Join(storeRoot, "extract"), 0755)` before `Run()`** (or
  assert on a store root where `extract/` was pre-created). This is the single
  most likely "file not found / no such directory" failure for an
  implementer who trusts the recipe blindly.
- **Store type strings:** `cc.FSB == "FS"`, `cc.FSS3 == "S3"` (`ccstore.go`).
  The payload's `store_type: "FS"` is the BlockFS; after `ConnectStores` the
  session is `*cc.FileDataStoreImpl[filesapi.BlockFS]`.
- **`ConnectStores` dependency policy:** same as GENERAL.md — local `replace`
  until the SDK version exporting `ConnectStores` is cut; remove the `replace`
  and bump the `require` then. Fallback if unavailable: replicate the connect
  loop inline (`cc.DataStoreTypeRegistry.New(storeType)` → assert
  `ConnectionDataStore` → `.Connect(ds)` → assign `Session`).

## 11. Appendix — self-contained implementation notes

*Functions under test (signatures, `package hdf`):*
- `DataExtract[T RasExtractDataTypes](input RasExtractInput, filepath string)
  error` — exported. `T` ∈ `int|int8|int16|int32|int64|float32|float64|string`.
- `AttributeExtract(input AttributeExtractInput, filepath string) error` —
  exported.
- `NewRasExtractor[T](filepath string) (*RasExtractor[T], error)`,
  `(rer *RasExtractor[T]) Close() error`,
  `(rer *RasExtractor[T]) GroupMembers(groupPath string) ([]string, error)`,
  `(rer *RasExtractor[T]) RunExtract(input RasExtractInput) error`,
  `(rer *RasExtractor[T]) Attributes(input AttributeExtractInput)
  (map[string]any, error)` — exported.
- `flattenArray[T any](input [][]T, index int) []T`,
  `columnMax[T RasExtractDataTypes](data [][]T, col int) T`,
  `columnMin[T RasExtractDataTypes](data [][]T, col int) T`,
  `isValueNaN(value reflect.Value) bool`,
  `toSlice[T any](dataset *util.HdfDataset) ([][]T, error)` — **unexported**;
  the test file is `package hdf`.
- `type extractErrors struct{ errors []error }` with `Err() error`,
  `Error() string` (always `"one or more errors occurred during extraction"`),
  `Unwrap() []error` — **unexported type**; reachable from the same package.
- `var writerAccumulator writerAccumulatorImpl` — **unexported global**;
  `.Data map[string][]map[string]any`, `.Reset()`.
- `type RasExtractInput struct{ DataPath string; Attributes bool; GroupPath,
  GroupSuffix, MatchPattern, ExcludePattern string; Postprocess []string;
  Colnames []string; ColNamesDataset string; StringSizes []int; DataType
  reflect.Kind; WriteData, WriteSummary bool; WriterType
  RasExtractWriterType; WriteBlockName string; Accumulate bool }` — exported.
- `type AttributeExtractInput struct{ AttributePath string; AttributeNames
  []string; WriterType RasExtractWriterType; WriteBlockName string }` —
  exported.
- `type RasExtractorOutputBlock[T RasExtractDataTypes] struct{ Dataset string
  "json:\"dataset\""; Columns []string; Data NaNSafeMatrix[T]; Summaries
  map[string][]any; Record map[string]any; RasExtractData RasExtractData[T]
  "json:\"-\"" }` — exported.
- Writer constants: `ConsoleWriter = "console"`, `JsonWriter = "json"`,
  `CsvWriter = "csv"` (unwired — the invalid-type probe), `EventDbWriter`,
  `ByteBuffer` (unwired).

*`go-hdf5` read API (for golden values, `util/dataset.go` @ pinned version):*
```go
f, err := util.OpenFile(path)                    // *hdf5.File
ds, err := util.NewHdfDataset(datapath, util.HdfReadOptions{
    Dtype: reflect.Float32,   // or Float64 / Int32 / String
    File:  f,
    ReadOnCreate: true,
})
ds.Rows() int; ds.Cols() int
row := make([]float32, ds.Cols())                // MUST pre-allocate to Cols()
ds.ReadRow(i, &row)                              // panics/recovered-error if not
col := make([]float32, ds.Rows())
ds.ReadColumn(c, &col)
ds.Close()
```
For the string `Name` dataset use `Dtype: reflect.String` and `make([]string,
1)` rows (1-D reads back as 1 col); trim trailing spaces before comparing.

*Payload shape (Appendix B — `testData/actions/extract/ras-extract/payload`):*
```json
{
  "attributes": { "modelPrefix": "Duwamish_17110013", "plan": "01" },
  "stores": [{ "name": "data", "store_type": "FS", "profile": "FFRD",
               "params": { "root": "/tmp/ras-runner-test-store" } }],
  "inputs": [{ "name": "model-results", "store_name": "data",
               "paths": { "hdf": "Duwamish_17110013.p01.hdf" } }],
  "outputs": [{ "name": "extract", "store_name": "data",
                "paths": { "extract": "extract/boundary-condition-peak.json" } }],
  "actions": [{ "name": "ras-extract", "type": "ras-extract",
                "attributes": { ...per-test set from §7... } }]
}
```
The `inputs` block is **ignored by the action** (path comes from `MODEL_DIR`);
keep it for payload validity.

*File header / build tags:*
```go
//go:build unit

package hdf
```
One file (`ras-extractor_test.go`, **replaced**) holds all tests above. Keep
the existing helpers (§6); reuse `copyFile` from `ras-extract-action_test.go`
(same package, same build tag — it currently has **no** build tag; if the
implementer adds `//go:build unit` to `ras-extractor_test.go`, `copyFile`
stays available because it lives in the other file — do **not** move it).

*Minimal skeleton (shape, not implementation):*
```go
//go:build unit

package hdf

import (
    "encoding/json"
    "errors"
    "math"
    "os"
    "path/filepath"
    "reflect"
    "regexp"
    "strings"
    "testing"

    cc "github.com/usace-cloud-compute/cc-go-sdk"
    "ras-runner/internal/testutil"
    "github.com/usace-cloud-compute/go-hdf5/util"
)

const (
    srcHdfFixture = "src.hdf"
    tsBase        = "/Results/Unsteady/Output/Output Blocks/Base Output/Unsteady Time Series"
    bcGroup       = tsBase + "/Boundary Conditions"
    summaryGroup  = "/Results/Unsteady/Summary"
    payloadPath   = "../../../testData/actions/extract/ras-extract/payload" // repo-relative fallback
)

func duwamishPath(t *testing.T) string { /* §6 */ }
func resetAccumulator(t *testing.T)    { /* §6 */ }
func accumulatorJson(t *testing.T) string { /* §6 */ }

// buildRunner loads the payload, edits root+action attrs, connects stores,
// and returns (*cc.PluginManager, *RasExtractAction) ready for Run().
func buildRunner(t *testing.T, actionAttrs map[string]any, storeRoot string) *RasExtractAction { /* §6 */ }

func TestDatasetExtractGroupWithPostprocess(t *testing.T) {
    resetAccumulator(t)
    fpath := duwamishPath(t)
    if err := DataExtract[float32](RasExtractInput{
        GroupPath: bcGroup, Colnames: []string{"stage", "flow"},
        Postprocess: []string{"max"},
        ExcludePattern: "Flow per Face|Stage per Face|Flow per Cell",
        DataType: reflect.Float32, WriteSummary: true,
        WriterType: JsonWriter, WriteBlockName: "bcline_peak",
    }, fpath); err != nil { t.Fatalf("DataExtract: %v", err) }
    for _, entry := range writerAccumulator.Data["bcline_peak"] {
        for name, v := range entry {
            if regexp.MustCompile(`Flow per Face|Stage per Face|Flow per Cell`).MatchString(name) {
                t.Errorf("excluded %q", name)
            }
            block, _ := v.(RasExtractorOutputBlock[float32])
            if block.Dataset != bcGroup+"/"+name { t.Errorf("dataset %q", block.Dataset) }
            if name == "S_GRN10" { /* assert Summaries["max"] ~ [9.0240, 116.625] */ }
        }
    }
}
// ... remaining tests per §7 ...
```

*What the implementer does NOT need to read:* the rest of `actions/`, `ras/`,
`fragilitycurve/`, other test files (except to reuse `copyFile`), the
`ras-extract-action.md` user doc, or the cc-go-sdk / go-hdf5 / filesapi
internals — the verified API surface and the `Put`/`MkdirAll` wrinkle are
stated above. The only production file to read is
`actions/extract/hdf/ras-extractor.go` (and, if desired, the 90-line
`ras-extract-action.go` `Run`, whose full contract is in §2.4–2.5).
