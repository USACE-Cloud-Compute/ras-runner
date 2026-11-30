# Test plan — `update-outletts-data_test.go`

> **Read `docs/plans/test/GENERAL.md` first.** It holds the shared context this
> plan assumes: the testing tiers, the `MODEL_DIR` override (Section 2 Change A),
> the skip helpers (Change B), the cc-go-sdk `PluginManager` construction
> (Section 4, including the exported `cc.ConnectStores` and the `go.mod`
> `replace` policy), the test-data spec (Section 5), and the CI/env setup.
> This file is self-contained for everything *specific* to the
> update-outlet-ts test.

- **Test file:** `actions/link/update-outletts-data_test.go` — **replace**
  (exists, stale: it points at hardcoded `/workspaces/cc-ras-runner/...` paths
  and asserts nothing).
- **Package:** `package actions` (same package as the action. Strictly not
  required — every symbol `Run()` uses is exported — but matches every other
  test in `actions/link/` and keeps the door open for unexported helpers).
  **Replacing the file means preserving, not rewriting, the shared helpers**
  it currently defines: the `testutilDir()` helper (`RAS_RUNNER_TEST_DATA`
  env, else `./testData` — same body as the one in
  `update-breach-data_test.go`) must be kept — sibling tests call it, and
  deleting it breaks their compilation. The old `TestOutletTSAction` and its
  stale `/workspaces/...` constants are dropped; everything new in this plan
  is added alongside.
- **Production file under test:** `actions/link/update-outletts-data.go` (the
  *only* production file the implementer needs to read, in addition to this
  plan + `GENERAL.md`).
- **Documentation:** `actions/link/update-outletts-data.md` (attribute table
  and process flow — consistent with the source, no contradictions).
- **Fixtures:**
  - `actions/link/testdata/update-outletts-data/src.hdf` — **already in place**
    (assumed; see Section 4.1 for what it must contain, which the test
    verifies at runtime via the non-tautology guard).
  - `testData/ElkRiver_at_Sutton.b01` (present).
  - `testData/actions/link/update-outletsts-data/payload` (present — the
    sample payload demonstrating an integration test run; note the directory
    spelling — **update-outletsts-data**).

---

## 1. How the action works (verified from source)

Registered name: `update-outlet-ts-bfile` (`cc.ActionRegistry.RegisterAction` in
`init()`). Struct:

```go
type UpdateOutletTSAction struct {
    cc.ActionRunnerBase
    ModelDir string
}
```

### Attribute inventory (Step 3)

All four are read with `a.Action.Attributes.GetString(...)` → **all required
strings**. The order in which they are read matters, because the first missing
attribute determines which error is returned.

| Attribute | Type | Required | Semantics |
|---|---|---|---|
| `bFile` | string | yes | b-file name, resolved as `ModelDir + "/" + bFile` (raw `fmt.Sprintf`, no store-root prepending). |
| `outletTS` | string | yes | **Substring** matched against each `*ras.OutletTS` block's `Name` via `strings.Contains`. First match wins. |
| `hdfDataPath` | string | yes | HDF5 dataset path *inside* `hdfFile`; read as **float32** with `ReadOnCreate: true`. |
| `hdfFile` | string | yes | HDF5 file name, resolved as `ModelDir + "/" + hdfFile`; opened `F_ACC_RDWR` (RDWR). |

`ModelDir`: if the struct field is empty it falls back to `actions.MODEL_DIR`
(GENERAL.md Change A — already implemented: `var MODEL_DIR` reads the
`MODEL_DIR` env var at init time).

### Control flow and exact error strings (Step 4)

The `Run()` sequence, with the exact error string for each branch (copied
verbatim — tests assert with `strings.Contains`):

1. `ModelDir == ""` → `a.ModelDir = actions.MODEL_DIR`.
2. `GetString("bFile")` fails → `"action attributes do not include a bFile"`.
3. `GetString("outletTS")` fails → `"action attributes do not include an outletTS"`.
4. b-file path `ModelDir/bFile` does not exist →
   `"input source %s, was not found in local directory. Run copy-local first"`
   where `%s` is the **full** `ModelDir/bFile` path.
5. `ras.InitBFile(bfilePath)` fails →
   `"unable to initialize the bfile: <err>"`.
6. Block scan: first `*ras.OutletTS` whose `Name` **contains** `outletTS` wins;
   records its index `outletTSIdx` (index 0 is always the RAS version block, so
   a match is never at index 0).
7. No match (`outletTSIdx == 0` after the scan) →
   `"could not find the outlet TS named %s"`.
8. `GetString("hdfDataPath")` fails → `"action attributes do not include a hdfDataPath"`.
9. `GetString("hdfFile")` fails → `"action attributes do not include a hdfFile"`.
10. `hdf5.OpenFile(ModelDir/hdfFile, F_ACC_RDWR)` fails →
    `"unable to open the hdf destination file: <err>"`.
11. `util.NewHdfDataset(hdfDataPath, {Dtype: Float32, ReadOnCreate: true})`
    fails → `"unable to get the desitional dataset values from hdf: <err>"`.
12. `flows := make([]float32, outletTS.RowCount)`;
    `destVals.ReadColumn(1, &flows)` fails →
    `"failed to read flows column from outletTS hdf: <err>"`.
13. `outletTS.UpdateFloatArray(flows)` (replaces every `FlowData.Flow`, keeps
    `Index`; errors if lengths differ) fails →
    `"failed to update the outlet float array: <err>"`.
14. `bf.BfileBlocks[outletTSIdx] = outletTS`; `bf.Write()` fails →
    `"failed to write bfile to a byte array: <err>"`.
15. **`os.WriteFile(bfilePath, resultBytes, 0600)` — the rewritten b-file is
    written back in place.** This is the side effect: `Run()` returns only an
    error, so the assertion must **re-read the staged b-file** after `Run()`.

Notes on behavior:

- **Column 1 (1-based) of `hdfDataPath` is the flow series** — column 0 is
  assumed to be the time column and is ignored.
- **No row-count check:** `flows` is pre-allocated to
  `outletTS.RowCount`; `ReadColumn` copies whatever fits. If the HDF dataset has
  fewer rows, the tail stays zero-filled and `Run()` succeeds — a known gap,
  flagged in the matrix, not tested.
- The b-file round trip is **reformatted**: `Write()` re-emits every block
  (8-char fixed-width cells, 5 index/flow pairs per line, `Outlet TS - <name>`
  header, count line, sentinel/extra lines preserved in `ExtraLines`).
  Assertions must re-parse with `ras.InitBFile` and compare **values**, never
  whole-file bytes.

## 2. Testing strategy

**Logic/adapter split (Step 2):** the action has **no pure-logic layer** —
`Run()` *is* the whole action (attribute parsing → path resolution → HDF5 read
→ b-file mutation → in-place write, all in one method). There is nothing to
extract and no exported helper that takes plain arguments. **A production
refactor is therefore *not* required**: the test drives `Run()` directly.

Because the logic and the adapter are the same method, this is a **fixture-tier
plan**: every test runs the real action end-to-end against a real RAS b-file
and a real (RAS-generated) results HDF5. The `unit` tier is not applicable —
there is no SDK-free function to unit-test.

**Tier:** `fixture` (GENERAL.md Section 1). Every test calls
`skipIfNoTestData(t)` (Change B) at the top; with `RAS_RUNNER_TEST_DATA=./testData`
set in CI the tests run, without it they skip cleanly. Needs the HDF5 C
library (the `hdf5-base` CI image).

**`cc.PluginManager` classification (Step 5):** `Run()` calls **no
`PluginManager` method at all** — it only reads `a.Action.Attributes` (a plain
map) and its own `ModelDir` field. It does **not** call `GetInputDataSource`,
`GetStore`, `GetReader`/`GetWriter`, or any store-backed API. **Implication:
no `cc.PluginManager`, no `CcStore`, no `CC_*` env, no `cc.ConnectStores`,
no `cc.RegisterStoreTypes` are needed.** The runner is built exactly the way
the existing `TestOutletTSAction` and `newUBDRunner` in
`update-breach-data_test.go` do it: a bare `cc.Action` literal with an
`IOManager{Attributes: ...}`. (The one payload-wiring test in Section 6.5
does build a `cc.PluginManager` from the on-disk payload per GENERAL.md
Section 4 — but likewise never connects or consults the payload's store.)

## 3. Tier / tag split

| Tag | Tests | Env needed |
|---|---|---|
| `fixture` | all of them (one file) | HDF5 C library; `RAS_RUNNER_TEST_DATA` (default `./testData`) for the b-file + payload; `src.hdf` is checked in under `actions/link/testdata/` (Section 3 convention) so it needs no env. |

One test file: `actions/link/update-outletts-data_test.go` with
`//go:build fixture` at the top. (If the team prefers the
`update-breach-data_test.go` style — no build tag, rely on the skip helper —
that is also acceptable; the skip helper makes the absence of data a skip, not
a failure. The `fixture` tag additionally keeps them out of `go test` runs
that pass no tags at all. Pick one and say which in the file header comment.)

## 4. Fixtures

### 4.1 `actions/link/testdata/update-outletts-data/src.hdf` — **already in place**

A small, checked-in (self-contained, Section 3 convention) **results-style
HDF5**, generated by HEC RAS (per the data spec in GENERAL.md Section 5 it may
only be an RAS product, never synthesized). Assumed to exist; the test
verifies its shape and non-tautology at runtime (guards below) so a wrong
fixture fails loudly instead of passing vacuously.

- **Dataset:** a 2-D **float32** dataset at the path stored in the payload
  attribute `hdfDataPath` — i.e.
  `Event Conditions/Unsteady/Boundary Conditions/Flow Hydrographs/
  SA Conn: nid_tx00008 (Outlet TS: LW Outlet #1)`
  (the dataset path is a *leaf name containing spaces and parentheses*, under
  the group chain `Event Conditions/Unsteady/Boundary Conditions/Flow
  Hydrographs`).
- **Shape:** **{577, 2}** — `N == 577` is the `RowCount` of the
  `SuttonDam_OUT` block in `testData/ElkRiver_at_Sutton.b01` (verified: count
  line `     577`). Column 0 = time values, column 1 = flow values.
- **Provenance:** extracted from a real RAS results file
  (e.g. `testData/lewisville.p01.tmp.hdf` or `lewisville.p01.hdf`) via
  `h5copy -p`, keeping the exact dataset path. (If it were ever missing,
  regenerate once with `h5copy -p` and check it in; do **not** synthesize it
  with `go-hdf5` — the data spec forbids it.)
- **Runtime guards (asserted at the top of the primary test, `t.Fatalf` if
  violated):**
  - `ds.Rows() == 577` and `ds.Cols() == 2` — the action allocates
    `make([]float32, 577)` for `ReadColumn(1, ...)`; a different shape would
    silently zero-pad or error.
  - **Non-tautology:** column 1 must differ from the b-file's current flow
    values for the majority of rows:
    `#{ i : |src[i][1] - before.Flow[i]| > 1e-6 } >= 500 of 577`.
    (The b-file's flows are ~75–2800 cfs; a real RAS flow series will not
    match that pattern for 500+ rows. If the fixture ever violates the guard,
    the fixture is wrong — fix the fixture, not the assertion.)
- **No synthetic error-path fixtures are committed.** The error paths in
  Section 6.3 need at most a text file under an `.hdf`/`.b01` name (plain
  `os.WriteFile` into the test's `t.TempDir()`) — see Section 7.

### 4.2 `testData/ElkRiver_at_Sutton.b01` (present, do not modify)

Real RAS b-file (HEC-RAS 6.3.1, September 2022 header). Contains exactly one
`Outlet TS` block:

- Header line: `Outlet TS - SA Conn: SuttonDam (Outlet TS: SuttonDam_OUT)`
  → block `Name` = `SA Conn: SuttonDam (Outlet TS: SuttonDam_OUT)`.
- `RowCount` = **577**; 5 index/flow pairs per line, 8-char cells.
- Row 0 index `0.00000000` (leading space in the 8-char cell), flows start
  `111.9548`.
- The b-file's first block is the RAS version block (index 0), so the
  action's `outletTSIdx` guard ("never zero") is naturally safe here.

### 4.3 Payload fixture (present — reference only)

`testData/actions/link/update-outletsts-data/payload` (directory is spelled
**update-outletsts-data** — the payload exists; the b-file it references,
`lewisville.b01`, is present in `testData/`, and its `hdfFile`
`lewisville.p01.tmp.hdf` is present too — but this plan stages the **ElkRiver**
b-file and the **checked-in** `src.hdf` instead, so the payload's attribute
values are *repointed in-memory*; the payload is used for its shape and its
store wiring, mirroring the integration-test run):

```json
{
  "actions": [
    {
      "name": "update-outlet-ts-bfile",
      "type": "link",
      "attributes": {
        "bFile": "lewisville.b01",
        "hdfDataPath": "Event Conditions/Unsteady/Boundary Conditions/Flow Hydrographs/SA Conn: nid_tx00008 (Outlet TS: LW Outlet #1)",
        "hdfFile": "lewisville.p01.tmp.hdf",
        "outletTS": "SA Conn: nid_tx00008 (Outlet TS: LW Outlet #1)"
      },
      "stores": [
        { "name": "FFRD", "store_type": "S3", "profile": "FFRD",
          "params": { "root": "model-library/ffrd-trinity" } }
      ]
    }
  ]
}
```

Edits applied **in-memory** after `json.Unmarshal` (no new fixture file):

1. `actions[0].attributes.bFile`: `"lewisville.b01"` → `"ElkRiver_at_Sutton.b01"`
2. `actions[0].attributes.hdfFile`: `"lewisville.p01.tmp.hdf"` → `"src.hdf"`
3. `actions[0].attributes.outletTS`: → `"SuttonDam_OUT"` (a unique substring of
   the ElkRiver block name).
4. `actions[0].attributes.hdfDataPath`: **unchanged** — `src.hdf` was built to
   carry the dataset at exactly this path.

## 5. Setup (shared)

Every test:

1. `skipIfNoTestData(t)` (Change B) at the top.
2. `modelDir := t.TempDir()`.
3. Stage the b-file: `copyFile(t, filepath.Join(testutilDir(), "ElkRiver_at_Sutton.b01"), filepath.Join(modelDir, "ElkRiver_at_Sutton.b01"))`.
   `testutilDir()` is the existing helper kept from the file being replaced
   (`RAS_RUNNER_TEST_DATA` env, else `./testData` — tests run with CWD =
   package dir `actions/link/`).
4. Stage `src.hdf`: `copyFile(t, filepath.Join("testdata/update-outletts-data", "src.hdf"), filepath.Join(modelDir, "src.hdf"))`
   (the checked-in fixture; skip via `requireFixture` if somehow absent).
5. **Set the `ModelDir` field directly** — `UpdateOutletTSAction` has a
   `ModelDir string` field (GENERAL.md Change A), so **no env var and no
   `actions.MODEL_DIR` override is needed**:

   ```go
   runner := UpdateOutletTSAction{
       ActionRunnerBase: cc.ActionRunnerBase{
           ActionName: "update-outlet-ts-bfile",
           Action:     cc.Action{Type: "update-outlet-ts-bfile",
                                 IOManager: cc.IOManager{Attributes: attrs}},
       },
       ModelDir: modelDir,
   }
   ```

   (One test — `TestUpdateOutletTSAction_ModelDirFallback` — deliberately
   leaves the field empty and points `actions.MODEL_DIR` at the temp dir via
   the existing `setModelDir(t, dir)` helper in `refline-to-bc_test.go`,
   which restores the original value in `t.Cleanup`.)

**Wrinkles (Step 6) — record of the scan:**

- **No `cc.PluginManager` at all** (see Section 2) — the dominant wrinkle of
  the sibling actions (store-backed `GetReader`/`CopyFileToRemote`) does not
  apply here.
- **In-place write:** `Run()` mutates the staged b-file and returns only an
  error — every success-path assertion re-reads the file from disk.
- **Reformatting round trip:** the rewritten file is not byte-identical to the
  original even for a no-op (block re-emission). Compare parsed values, or
  byte-compare **before vs. after** `Run()` (not against the checked-in
  original).
- **`F_ACC_RDWR`:** the action opens `src.hdf` read-write. Copying the
  fixture into `t.TempDir()` (step 4) means the checked-in fixture is never
  opened RDWR and never modified.
- **Substring match:** `strings.Contains(outts.Name, outletTS)` — the
  attribute may be any substring of the block name; the happy path uses the
  short unique `SuttonDam_OUT`, the "no match" test uses a substring that
  matches nothing.
- **Raw `ModelDir + "/" + name` paths** (no `GetAbsolutePath`): because the
  test sets `ModelDir` to a temp dir and stages by bare name, relative
  attribute values work as-is. No absolute-path injection is needed (unlike
  column-to-bc).
- **No package-level globals** in this action (no `writerAccumulator` —
  that is `actions/extract/hdf` only), so no `Reset()` is needed.

## 6. Test cases

All in `actions/link/update-outletts-data_test.go`, `//go:build fixture`,
`package actions`.

### 6.1 `TestUpdateOutletTSAction_Run_UpdatesFlows` — **primary coverage**

- **Inputs:** staged ElkRiver b-file + `src.hdf`; attributes exactly as in the
  (repointed) payload: `bFile: "ElkRiver_at_Sutton.b01"`,
  `outletTS: "SuttonDam_OUT"`, `hdfFile: "src.hdf"`,
  `hdfDataPath: <payload's hdfDataPath>`.
- **Before:** parse the staged b-file with `ras.InitBFile`, find the single
  `*ras.OutletTS` block, snapshot `beforeIdx[i] = TimeSeries[i].Index`,
  `beforeFlow[i] = TimeSeries[i].Flow` (i in 0..576). Read the golden from
  `src.hdf` with `util.NewHdfDataset(hdfDataPath, {Dtype: reflect.Float32,
  File: f, ReadOnCreate: true})` and `ReadColumn(1, &golden)`
  (`golden := make([]float32, 577)`).
  **Guard (fixture health):** assert
  `#{i : |golden[i] − beforeFlow[i]| > 1e-6} >= 500`, else `t.Fatalf`
  (the fixture violates the non-tautology requirement — fail loudly).
- **Act:** `runner.Run()`; assert `err == nil`.
- **Assert (re-parse the staged b-file):**
  - exactly one `*ras.OutletTS` block; its `Name` still
    `SA Conn: SuttonDam (Outlet TS: SuttonDam_OUT)` and
    `RowCount == 577` (row count unchanged).
  - `len(TimeSeries) == 577`.
  - **Index column untouched:** `afterIdx[i] == beforeIdx[i]` for all 577
    (exact float32 equality — the index cells are re-emitted through the same
    8-char formatter, so they must round-trip exactly; if a real-world
    rounding discrepancy appears it is a product bug in the round trip, not
    the action).
  - **Flow column replaced:** `afterFlow[i] == golden[i]` for all 577, compared
    with a float32-equality helper `near32` (exact, or
    `|a−b|/max(1,|a|) < 1e-6`): the values travel
    HDF5 float32 → `[]float32` → `FlowData{Flow: float32}` → `%8.8f` cell →
    re-parse; 8 decimal digits preserve float32 exactly, so near-exact equality
    is the right bar.
  - **Mutation proved:** `#{i : afterFlow[i] != beforeFlow[i]} >= 500`.
  - **Wrong-column guard:** let `srcCol0` be column 0 of `src.hdf`
    (`ReadColumn(0, ...)`). Assert
    `#{i : afterFlow[i] == srcCol0[i]} < 10` — i.e. the flows do *not* equal
    the time column (catches a 1-based/0-based off-by-one in
    `ReadColumn(1, ...)`).

### 6.2 `TestUpdateOutletTSAction_Run_OnlyTargetBlockChanged`

- Same setup and `Run()` as 6.1.
- **Assert:** every **non-OutletTS** block is a `*ras.DefaultBlock` and is
  byte-identical to its original rows: for each such block,
  `reflect.DeepEqual(after.Rows, before.Rows)` (blocks are re-emitted verbatim
  by `DefaultBlock.ToBytes`). This pins "the action touches exactly one
  block".

### 6.3 Error paths — `TestUpdateOutletTSAction_Run_Errors`

Table-driven (`t.Run` subtests); each stages a `modelDir` (b-file present
unless noted) and builds the runner with the mutated attributes. No HDF5 file
is needed for subtests a–f (the failures occur before any HDF5 open).

| # | Name | Setup / mutation | `Run()` must return an error containing (verbatim) |
|---|---|---|---|
| a | `missing bFile` | attrs without `bFile` | `action attributes do not include a bFile` |
| b | `missing outletTS` | attrs without `outletTS` | `action attributes do not include an outletTS` |
| c | `bFile not found` | `bFile: "does-not-exist.b01"` (nothing staged) | `was not found in local directory. Run copy-local first` **and** the full staged path `filepath.Join(modelDir, "does-not-exist.b01")` (the message embeds it) |
| d | `unparseable bfile` | stage `src.hdf` bytes under the name `bogus.b01` (a text/HDF5 file is not a valid b-file) | `unable to initialize the bfile:` |
| e | `no matching outlet TS` | real staged b-file; `outletTS: "NoSuchOutlet"` | `could not find the outlet TS named NoSuchOutlet` |
| f | `missing hdfDataPath` | real b-file, `outletTS: "SuttonDam_OUT"`, attrs without `hdfDataPath` | `action attributes do not include a hdfDataPath` |
| g | `missing hdfFile` | as f plus `hdfDataPath` present, no `hdfFile` | `action attributes do not include a hdfFile` |
| h | `hdf file not found` | `hdfFile: "missing.hdf"` (not staged) | `unable to open the hdf destination file:` |
| i | `bad hdf file` | stage a plain-text file as `bad.hdf` | `unable to open the hdf destination file:` |
| j | `bad dataset path` | real `src.hdf`; `hdfDataPath: "No/Such/Dataset"` | `unable to get the desitional dataset values from hdf:` (note the source's spelling *desitional*) |

For subtests **d–j** the test additionally asserts the staged b-file is
**byte-identical** to the pre-`Run()` snapshot (all failures occur before the
write at step 15).

### 6.4 `TestUpdateOutletTSAction_ModelDirFallback`

Pins the `ModelDir`-field → `actions.MODEL_DIR` fallback:

- Stage as usual in `modelDir`, but build the runner with `ModelDir: ""` and
  call `setModelDir(t, modelDir)` (the existing helper in
  `refline-to-bc_test.go`: assigns `actions.MODEL_DIR = dir` and restores it in
  `t.Cleanup`).
- `Run()` returns nil; the staged b-file's flow column equals the
  `src.hdf` golden (assert as in 6.1, at least the middle third of rows and
  the count).

### 6.5 `TestUpdateOutletTSAction_Run_FromPayload` — payload-wiring (integration-shape)

The payload the user referenced as "a sample payload demonstrating an
integration test run" is exercised here to prove the payload-driven wiring
works: the payload decodes, its action's attributes drive `Run()`, and the
file is rewritten.

1. `requireFixture(t, testutilDir(), "actions/link/update-outletsts-data/payload")`;
   read + `json.Unmarshal` into `cc.Payload`; assert one action and
   `payload.Actions[0].Name == "update-outlet-ts-bfile"`.
2. Apply the four in-memory attribute edits from Section 4.3.
3. Stage the ElkRiver b-file + `src.hdf` in `modelDir` (as in Section 5);
   snapshot the b-file bytes.
4. Build `pm := &cc.PluginManager{Payload: payload}`,
   `pm.IOManager.SetParent(&pm.IOManager)`,
   `pm.Actions[i].IOManager.SetParent(&pm.IOManager)` (GENERAL.md Section 4),
   then the runner with `Action: pm.Actions[0]`, `PluginManager: pm`,
   `ModelDir: modelDir`.
5. `Run()` returns nil; the staged b-file bytes **differ** from the snapshot
   (the action rewrites in place), and the re-parsed flow column equals the
   golden (as in 6.1).

**Note on stores:** the payload carries an `FFRD`/S3 store, but `Run()` never
touches a store or a data source, so `cc.RegisterStoreTypes()` /
`cc.ConnectStores` are **not** called and the test needs no `CC_*`/AWS env —
it runs in CI like every other test here. (No `Paths["hdf"]` injection is
needed either: this action never reads `Paths[...]` — it resolves everything
from `ModelDir` + attributes.)

## 7. Synthetic data (error paths)

No committed synthetic fixtures. The in-test files (all in `t.TempDir()`):

- **`bogus.b01`** (subtest d): `os.WriteFile(modelDir + "/bogus.b01",
  []byte("this is not a b file\n"), 0600)` — `ras.InitBFile` must reject it
  (its rows are not 8-char-cell rows / no valid version block).
- **`bad.hdf`** (subtest i): `os.WriteFile(modelDir + "/bad.hdf",
  []byte("not an hdf5 file"), 0600)` — `hdf5.OpenFile` fails on non-HDF5
  bytes.

Both are one-liners; no `go-hdf5` write API is required, so the
"build with `go-hdf5` if the write API fights you" fallback from
`column-to-bc.md` is not needed here.

## 8. Verification matrix

| Concern | Caught by |
|---|---|
| Flow column replaced by HDF col 1 (the migration) | `Run_UpdatesFlows` (all 577 rows vs golden) |
| Correct column read — no 1-vs-0 off-by-one | `Run_UpdatesFlows` wrong-column guard (`!= srcCol0` for ≥ 567 rows) |
| Index column untouched | `Run_UpdatesFlows` (exact equality, all rows) |
| Row count unchanged | `Run_UpdatesFlows` (`RowCount == 577`, `len(TimeSeries) == 577`) |
| Only the matched block is modified | `Run_OnlyTargetBlockChanged` |
| Substring outlet-TS lookup finds the right block | `Run_UpdatesFlows` (attribute `SuttonDam_OUT`, block name asserted) |
| No-match error | `Run_Errors/no matching outlet TS` |
| All four attribute-missing errors (exact strings) | `Run_Errors` a/b/f/g |
| b-file missing (copy-local message, full path in error) | `Run_Errors/bFile not found` |
| Unparseable b-file | `Run_Errors/unparseable bfile` |
| HDF file missing / not an HDF5 | `Run_Errors/hdf file not found`, `bad hdf file` |
| Bad dataset path | `Run_Errors/bad dataset path` |
| No b-file side effects on any error path | `Run_Errors` d–j byte-compare |
| `ModelDir` field is used when set | every test (temp dir, field set directly) |
| `actions.MODEL_DIR` fallback when field empty | `ModelDirFallback` |
| Payload shape decodes and drives `Run()` (integration wiring) | `Run_FromPayload` (runs store-free; the payload's S3 store is never consulted) |
| **Gap (flagged, not tested):** HDF dataset with fewer rows than
  `outletTS.RowCount` → zero-padded tail, `Run()` succeeds. Reaching it needs
  a real RAS HDF5 with a mismatched row count (not synthesizable per the data
  spec). If it is ever deemed a bug, it is a separate production task. | — |

## 9. cc-go-sdk construction note

`Run()` performs **no store I/O and no `PluginManager` lookups** — it reads
only `a.Action.Attributes` and `a.ModelDir`. Therefore:

- The default construction is a bare `cc.Action` literal
  (`IOManager{Attributes: attrs}`) with no `PluginManager` at all — the
  `GENERAL.md` Section 4 recipe is **not** required for 9 of the 10 tests.
  Verified: `cc.ActionRunnerBase` carries `Action cc.Action` (a value, not a
  pointer) and `PluginManager *PluginManager` (may stay nil).
- The one payload test (6.5) uses the Section 4 recipe minus the store
  connection: disk payload → `PluginManager{Payload}` + `SetParent`. Because
  `Run()` performs no store I/O, **`cc.ConnectStores` is not called** — the
  payload's S3 store is left unconnected and never consulted, so the test
  runs store-free and env-free (no `CC_*`/AWS vars). The SDK dependency this
  plan relies on is only the standard payload/`IOManager` surface
  (`Action`, `Payload`, `IOManager.SetParent`, `ActionRunnerBase`); the local
  `replace github.com/usace-cloud-compute/cc-go-sdk => /workspaces/cc-go-sdk`
  in `go.mod` stays as-is (policy: remove the `replace` and bump the
  `require` when the SDK version is cut).

## 10. Appendix — self-contained implementation notes

The implementer needs **only** `actions/link/update-outletts-data.go` + this
plan + `GENERAL.md`. Nothing else in the codebase (the `ras` package surface
used is restated below).

### Functions under test

- `func (a *UpdateOutletTSAction) Run() error` — the only entry point.
  `UpdateOutletTSAction` is an exported struct with fields
  `cc.ActionRunnerBase` (embedded) and `ModelDir string`.

### `ras` package surface used by the tests (restated, no need to read `ras/`)

- `const TS_OUTFLOW_HEADER = "Outlet TS - "`;
  `const EndOfFlow = " 3.4E+38"`.
- `type OutletTS struct { Name string; RowCount int; TimeSeries []FlowData;
  ExtraLines []string }`;
  `type FlowData struct { Index float32; Flow float32 }` (both exported).
- `func InitBFile(bfilePath string) (*Bfile, error)`.
- `type Bfile struct { Filename string; BfileBlocks []BfileBlock;
  SNETidToStructName map[string]int }`;
  `type BfileBlock interface { UpdateFloat(float64) error;
  UpdateFloatArray([]float32) error; ToBytes() ([]byte, error);
  Header() string }`.
- `type DefaultBlock struct { Rows []string }` — every non-specialized block
  parses as this (the action's `readBFile` wraps non-`Breach Data` /
  non-`Outlet TS -` blocks in `&DefaultBlock{Rows: block}` — an addressable
  pointer, so the 6.2 block comparison works via a type assertion to
  `*ras.DefaultBlock`).
- `func (bf Bfile) Write() ([]byte, error)` — re-emits all blocks.
- `func (ots *OutletTS) UpdateFloatArray(values []float32) error` — errors
  `"flow data was not the same length as the target in the b file"` if
  `len(TimeSeries) != len(values)` (the action never hits this: it allocates
  exactly `RowCount` values).
- Cell formatting: `convertFloatToBfileCellValue` emits `%8.8f` of
  `math.Round(v*1e8)/1e8`, truncated to 8 chars — values survive the
  round trip at float32 precision; negative values or values ≥ 1e6 break the
  8-char cell (not applicable: RAS index/flow values here are 0–~3000).

### Verified dependency API surface (pinned versions in `go.mod`)

`github.com/usace-cloud-compute/go-hdf5 v0.0.0-20261118183623-c59d15dfc32d`:

- `hdf5.OpenFile(name string, flags int) (*File, error)`; flags
  `hdf5.F_ACC_RDONLY`, `hdf5.F_ACC_RDWR`; `f.Close() error`.
- `util.NewHdfDataset(datapath string, options util.HdfReadOptions)
  (*util.HdfDataset, error)` with
  `util.HdfReadOptions{Dtype: reflect.Float32, File: f, ReadOnCreate: true}`.
- `ds.Dims() []uint`, `ds.Rows() int`, `ds.Cols() int`, `ds.Close()`.
- `ds.ReadColumn(c int, dest interface{}) error` — `dest` is
  `*[]float32` **pre-allocated to `ds.Rows()`** (`make([]float32, ds.Rows())`);
  reading a column beyond `ds.Cols()` errors. (The action's `ReadColumn(1,
  &flows)` therefore needs a 2-column dataset.)
- `ds.ReadRow(r int, dest interface{}) error` — `dest` must be a `*[]float32`
  pre-allocated to exactly `ds.Cols()` (recovered panic → error otherwise).
- For assertions only; no writes are needed (no `CreateFile`/`CreateDataset`
  usage in this plan).

`github.com/usace-cloud-compute/cc-go-sdk` (local replace, see Section 9):

- `type Action struct { IOManager; Type, Description, Name string }` with
  `Attributes cc.PayloadAttributes` (i.e. `map[string]any`) on the embedded
  `IOManager`.
- `type Payload struct { IOManager; Actions []Action }`.
- `func (im *IOManager) SetParent(iom *IOManager)`.
- `func RegisterStoreTypes()`; `func ConnectStores(stores *[]DataStore) error`.
- `type ActionRunnerBase struct { ActionName string; ContinueOnError bool;
  PluginManager *PluginManager; Action Action }` (embedded by the action
  struct; `PluginManager` may be nil for this action).

### Existing in-repo helpers (same package — just call them)

- `copyFile(t, src, dest)` and `requireFixture(t, dir, name)` —
  `actions/link/helpers_test.go`.
- `setModelDir(t, dir)` — `actions/link/refline-to-bc_test.go` (assigns
  `actions.MODEL_DIR`, restores in `t.Cleanup`).
- `testutilDir()` — `RAS_RUNNER_TEST_DATA` else `./testData` (5-line body;
  lives in the file being replaced — keep it, and call it directly; do not
  duplicate it).
- `near32` exists in `hdf-to-hdf_test.go` (relative `1e-6`) — reuse it; if
  the build tag split makes it invisible, define a local `near32` with the
  same semantics.
- `skipIfNoTestData(t)` — the Change B helper (import the `internal/testutil`
  package if it exists, otherwise the package-local
  `helpers_test.go` variant; whichever the repo has when implementation
  starts — both shapes are in GENERAL.md Section 2).

### Minimal skeleton

```go
//go:build fixture

package actions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ras-runner/ras"

	cc "github.com/usace-cloud-compute/cc-go-sdk"
	"github.com/usace-cloud-compute/go-hdf5"
	"github.com/usace-cloud-compute/go-hdf5/util"
)

const (
	uotsDir = "testdata/update-outletts-data"
	// Same leaf dataset path as the payload attribute hdfDataPath.
	uotsHdfDataPath = "Event Conditions/Unsteady/Boundary Conditions/Flow Hydrographs/" +
		"SA Conn: nid_tx00008 (Outlet TS: LW Outlet #1)"
	uotsBFile    = "ElkRiver_at_Sutton.b01"
	uotsHdfFile  = "src.hdf"
	uotsNameSub  = "SuttonDam_OUT"
	uotsRowCount = 577
)

// newUOTSRunner builds the runner directly: Run() touches only
// Action.Attributes and the ModelDir field — no PluginManager needed.
func newUOTSRunner(modelDir string, attrs cc.PayloadAttributes) *UpdateOutletTSAction {
	return &UpdateOutletTSAction{
		ActionRunnerBase: cc.ActionRunnerBase{
			ActionName: "update-outlet-ts-bfile",
			Action: cc.Action{
				Type:        "update-outlet-ts-bfile",
				Description: "update outlet ts bfile",
				IOManager:   cc.IOManager{Attributes: attrs},
			},
		},
		ModelDir: modelDir,
	}
}

// stageUOTS copies the ElkRiver b-file and src.hdf into modelDir.
func stageUOTS(t *testing.T, modelDir string) {
	t.Helper()
	copyFile(t, filepath.Join(testutilDir(), uotsBFile), filepath.Join(modelDir, uotsBFile))
	copyFile(t, filepath.Join(uotsDir, uotsHdfFile), filepath.Join(modelDir, uotsHdfFile))
}

// outletTSBlock returns the single *ras.OutletTS in the parsed b-file.
func outletTSBlock(t *testing.T, p string) *ras.OutletTS {
	t.Helper()
	bf, err := ras.InitBFile(p)
	if err != nil {
		t.Fatalf("InitBFile(%s): %v", p, err)
	}
	var ots *ras.OutletTS
	for _, blk := range bf.BfileBlocks {
		if o, ok := blk.(*ras.OutletTS); ok {
			ots = o
		}
	}
	if ots == nil {
		t.Fatalf("no Outlet TS block in %s", p)
	}
	return ots
}

// readHdfColumn returns the 0-based column of the uots dataset in src.hdf.
func readHdfColumn(t *testing.T, path string, col int) []float32 {
	t.Helper()
	f, err := hdf5.OpenFile(path, hdf5.F_ACC_RDONLY)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	ds, err := util.NewHdfDataset(uotsHdfDataPath, util.HdfReadOptions{
		Dtype: reflect.Float32, File: f, ReadOnCreate: true,
	})
	if err != nil {
		t.Fatalf("open dataset: %v", err)
	}
	defer ds.Close()
	out := make([]float32, ds.Rows())
	if err := ds.ReadColumn(col, &out); err != nil {
		t.Fatalf("ReadColumn(%d): %v", col, err)
	}
	return out
}

func TestUpdateOutletTSAction_Run_UpdatesFlows(t *testing.T) {
	skipIfNoTestData(t)
	modelDir := t.TempDir()
	stageUOTS(t, modelDir)
	bfile := filepath.Join(modelDir, uotsBFile)

	before := outletTSBlock(t, bfile)
	if before.RowCount != uotsRowCount {
		t.Fatalf("fixture RowCount = %d, want %d", before.RowCount, uotsRowCount)
	}
	golden := readHdfColumn(t, filepath.Join(modelDir, uotsHdfFile), 1)
	srcCol0 := readHdfColumn(t, filepath.Join(modelDir, uotsHdfFile), 0)
	// fixture-health guard: src flows must differ from the b-file flows
	changed := 0
	for i := range before.TimeSeries {
		if !near32(before.TimeSeries[i].Flow, golden[i]) {
			changed++
		}
	}
	if changed < 500 {
		t.Fatalf("fixture tautology: only %d of %d rows differ from the b-file flows", changed, uotsRowCount)
	}

	runner := newUOTSRunner(modelDir, cc.PayloadAttributes{
		"bFile":       uotsBFile,
		"outletTS":    uotsNameSub,
		"hdfFile":     uotsHdfFile,
		"hdfDataPath": uotsHdfDataPath,
	})
	if err := runner.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}

	after := outletTSBlock(t, bfile)
	// ... assert (per the plan):
	//   after.Name == before.Name, after.RowCount == uotsRowCount
	//   Index[i] == before.TimeSeries[i].Index (exact) for all rows
	//   Flow[i]   == golden[i] (near32) for all rows
	//   #{Flow[i] != before.Flow[i]} >= 500
	//   #{Flow[i] == srcCol0[i]} < 10   (wrong-column guard)
}

func TestUpdateOutletTSAction_Run_OnlyTargetBlockChanged(t *testing.T) { /* ... */ }

func TestUpdateOutletTSAction_Run_Errors(t *testing.T) {
	// table-driven: subtests a–j from the plan; each asserts
	// strings.Contains(err.Error(), want) and (for d–j)
	// byte-identical staged b-file
}

func TestUpdateOutletTSAction_ModelDirFallback(t *testing.T) { /* ... */ }

func TestUpdateOutletTSAction_Run_FromPayload(t *testing.T) { /* ... */ }
```

### What the implementer does **not** need to read

The rest of `actions/` (the sibling actions' tests exist only as helpers —
their helper bodies are restated above), `ras/` (the API surface used is
restated above), `fragilitycurve/`, the cc-go-sdk internals (construction is
stated in Section 9), and `column-to-bc.md`/other plans (this plan is
self-contained). The only production file to read is
`actions/link/update-outletts-data.go`.
