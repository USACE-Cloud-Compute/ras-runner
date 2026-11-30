# Test plan — `hdf-to-hdf_test.go`

> **Read `docs/plans/test/GENERAL.md` first.** It holds the shared context this
> plan assumes: the testing tiers, the `testdata/` convention, the cc-go-sdk
> `PluginManager` construction (including the exported `cc.ConnectStores` and the
> `go.mod` `replace` policy), the test-data spec, and the CI/env setup. This file
> is self-contained for everything *specific* to the hdf-to-hdf test.

- **Test file:** `actions/link/hdf-to-hdf_test.go` — **new**
- **Package:** `package actions` (same package as the action — `HdftoHdfDatasetAction`
  and `CopyHdf5Dataset` are exported, but the test lives in `actions/link` and the
  package is `actions`, so it can call them directly without any import-path
  trickery).
- **Production file under test:** `actions/link/hdf-to-hdf.go` (the *only*
  production file the implementer needs to read, in addition to this plan +
  `GENERAL.md`).
- **Fixtures:** `actions/link/testdata/hdf-to-hdf/` (already created; see below).
  The single fixture file is named **`src.hdf`**.

---

## Testing strategy — split by what is actually under test

The hdf-to-hdf *logic* (open both files, check dimension compatibility, read
all rows from the source, write them to the destination) lives entirely in
`CopyHdf5Dataset(src, srcdataset, dest, destdataset)`. It takes **plain string
arguments only** — no `cc.DataStore`, no `cc.PluginManager`, no env vars, no
`MODEL_DIR` reference (line 63: `destpath := dest` — the commented-out
`actions.MODEL_DIR + "/" + dest` is dead code). It is **purely a file-to-file
HDF5 copy** and can be called directly with any two local paths.

`Run()` is a thin *adapter*: it resolves the input and output data sources by
name via `GetInputDataSource("src")` / `GetOutputDataSource("dest")`, checks
that `len(src.DataPaths) == len(dest.DataPaths)`, then loops over the
`DataPaths` map calling `CopyHdf5Dataset` with `src.Paths["hdf"]` and
`dest.Paths["hdf"]` as the file paths (read **raw** — no `GetAbsolutePath`).

**No production refactor is needed.** The logic is already isolated in
`CopyHdf5Dataset`.

**Tier / tag split:**
- `fixture` — `CopyHdf5Dataset` direct tests. Read real RAS HDF5 files from
  `actions/link/testdata/hdf-to-hdf/src.hdf` (already checked in) and
  synthetic files built at test time. Needs the HDF5 C library (rides on
  `hdf5-base` in CI). Calls `skipIfNoTestData` / `requireFixture` at the top.
- `fixture` — the single `Run()` adapter test. Exercises the cc-go-sdk wiring
  (`GetInputDataSource` / `GetOutputDataSource`). Same HDF5 requirement.

---

## How the action works (verified from source)

### `HdftoHdfDatasetAction.Run() error`

1. Calls `a.Action.GetInputDataSource("src")`. On error returns
   `"missing input datasource named src"`.
2. Calls `a.Action.GetOutputDataSource("dest")`. On error returns
   `"missing output source named dest"`.
3. If `len(src.DataPaths) != len(dest.DataPaths)`, returns
   `"src and dest datapath lengths do not match"`.
4. For each key in `src.DataPaths`, calls
   `CopyHdf5Dataset(src.Paths["hdf"], srcdatapath, dest.Paths["hdf"],
   dest.DataPaths[srckey])`. On error returns
   `"error copying from src to dest <srcdatapath>: <destdatapath>"`.
5. Returns `nil`.

**Attribute inventory (from `Run()`):**

| Attribute | Type | Required | Notes |
|-----------|------|----------|-------|
| `src` | `DataSource` | required | Input data source; `Paths["hdf"]` is the file path (read **raw**) |
| `dest` | `DataSource` | required | Output data source; `Paths["hdf"]` is the file path (read **raw**) |

No scalar attributes (`GetString`/`GetFloat` etc.) are read. The action is
driven entirely by the `DataSource` maps in the payload.

### `CopyHdf5Dataset(src, srcdataset, dest, destdataset string) error`

1. Opens `src` with `hdf5.OpenFile(src, hdf5.F_ACC_RDONLY)`. On error returns
   the raw HDF5 error.
2. Sets `destpath := dest` (line 63 — `actions.MODEL_DIR` is **not** used).
3. Opens `destpath` with `hdf5.OpenFile(destpath, hdf5.F_ACC_RDWR)`. On error
   returns the raw HDF5 error.
4. Opens the source dataset with `util.NewHdfDataset(srcdataset,
   HdfReadOptions{Dtype: reflect.Float32, File: srcfile, ReadOnCreate: true})`.
   On error returns the raw HDF5 error.
5. Opens the dest dataset with the same options on `destfile`. On error returns
   the raw HDF5 error.
6. If `srcVals.Cols() != dstVals.Cols()`, returns
   `"source column count doesnt equal dest column count"`.
7. If `srcVals.Rows() != dstVals.Rows()`, returns
   `"source row count doesnt equal dest row count"`.
8. Opens the dest dataset for writing: `destfile.OpenDataset(destdataset)`.
9. Reads every row of the source via `srcVals.ReadRow(i, &srcRow)` and
   flattens it into `data []float32` of length `rows*cols`.
10. Calls `writer.Write(data)`. Returns the write error if any.

**Branches and exact error strings:**

| Condition | Error string | Test |
|-----------|-------------|------|
| `src` data source missing | `"missing input datasource named src"` | `TestHdfToHdfRun_Adapter` subtest `missing src` |
| `dest` data source missing | `"missing output source named dest"` | `TestHdfToHdfRun_Adapter` subtest `missing dest` |
| `len(src.DataPaths) != len(dest.DataPaths)` | `"src and dest datapath lengths do not match"` | `TestHdfToHdfRun_Adapter` subtest `datapath length mismatch` |
| `srcVals.Cols() != dstVals.Cols()` | `"source column count doesnt equal dest column count"` | `TestCopyHdf5Dataset_ColMismatch` |
| `srcVals.Rows() != dstVals.Rows()` | `"source row count doesnt equal dest row count"` | `TestCopyHdf5Dataset_RowMismatch` |

---

## Fixtures (already created — checked in at `actions/link/testdata/hdf-to-hdf/`)

- **`src.hdf`** — a real RAS results HDF5 file (provided; assumed already in
  place). It contains at least one 2-D `float32` dataset. The exact dataset
  paths used in the test are recorded below and are verified at test start; if
  they are absent the test skips with a clear message. The test does **not**
  assume a specific dataset path beyond what is recorded in the plan.

  The test reads the dataset at the path stored in the constant
  `h5toH5SrcDataPath` (see "Setup" below). If that path does not exist in
  `src.hdf`, the test skips.

- **`dest.hdf`** — **not** a committed fixture. It is created at test time in
  `t.TempDir()` by copying `src.hdf` (byte-for-byte) so that the destination
  initially holds the *same* data as the source. This means the
  `CopyHdf5Dataset` success assertion must prove that the write actually
  happened (the dataset was re-written), not that it was already equal. To
  make the non-tautology assertion meaningful, the test overwrites a known
  cell in `dest.hdf` **before** calling `CopyHdf5Dataset` so the destination
  starts with a *different* value at that cell, and then asserts the value
  matches the source after the copy.

- **`payload-hdf-to-hdf`** — a `cc.Payload` JSON. It is a copy of
  `testData/actions/link/hdf_to_hdf/payload` with the following field edits:

  | Field | Original value | Test value |
  |-------|---------------|------------|
  | `stores[0].profile` | `"FFRD"` | `""` (empty, for local open) |
  | `stores[0].params.root` | `"hdf_to_hdf/LACPR"` | `"hdf-to-hdf"` |
  | `actions[0].inputs[0].paths.hdf` | `"/workspaces/cc-ras-runner/…/LACPR2_….hdf"` | `"src.hdf"` (relative; will be made absolute in-memory) |
  | `actions[0].inputs[0].data_paths.coastal_boundary` | `"DATA"` | the dataset path in `src.hdf` used by the test |
  | `actions[0].outputs[0].paths.hdf` | `"/workspaces/cc-ras-runner/…/SLaMM_2021_….hdf"` | `"dest.hdf"` (relative; will be made absolute in-memory) |
  | `actions[0].outputs[0].data_paths.coastal_boundary` | `"Event Conditions/…/2D: SLaMM BCLine: GULF"` | the same dataset path as the input (so `len` matches and the copy is valid) |

  **Unchanged:** `actions[0].type: "link"`, `actions[0].name: "hdf-to-hdf"`,
  `stores[0].store_type: "FS"`, `inputs[0].store_name: "FFRD"`,
  `outputs[0].store_name: "FFRD"`.

  > **Note on dataset paths:** the reference payload uses `"DATA"` as the src
  > dataset path and a long RAS BC path as the dest dataset path. The test
  > payload overrides both to the same path so that the dimension check
  > passes. The implementer must inspect `src.hdf` (via `h5ls` or a quick
  > Go program) to find a 2-D float32 dataset path and use it for both.
  > Record the chosen path in the test as the constant
  > `h5toH5SrcDataPath`. If `src.hdf` contains multiple 2-D float32 datasets,
  > pick the one with the most rows (to make the golden meaningful).

---

## Setup

### `fixture` — `CopyHdf5Dataset` direct tests

- Resolve the fixture: `dir := "testdata/hdf-to-hdf"`;
  `srcPath := filepath.Join(dir, "src.hdf")`.
- Skip if `src.hdf` is absent: `requireFixture(t, "src.hdf")`.
- For each test, create a temp dir with `t.TempDir()`.
- **Stage the source:** `copyFile(t, srcPath, filepath.Join(tmpDir, "src.hdf"))`.
- **Stage the destination:** copy `src.hdf` → `tmpDir/dest.hdf` (same bytes).
  Then overwrite one cell in `dest.hdf` so the post-copy assertion is
  non-tautological (see "Non-tautology" below).
- Call `CopyHdf5Dataset(absSrc, h5toH5SrcDataPath, absDest, h5toH5DestDataPath)`
  directly. No `MODEL_DIR`, no env vars, no `cc.PluginManager`.

### `fixture` — `Run()` adapter test

1. Decode `payload-hdf-to-hdf` → `cc.Payload` (load from disk — **no
   `CcStore`, no `InitPluginManager`, no `CC_*` env**).
2. **Connect the payload's stores** with the exported SDK helper
   `cc.ConnectStores(&payload.Stores)` (see `GENERAL.md` Section 4).
   This populates each `DataStore.Session` the way production does.
   For the `FS` store it is env-free.
3. **Set absolute paths in-memory:**
   - `payload.Inputs[0].Paths["hdf"] = filepath.Join(tmpDir, "src.hdf")`
   - `payload.Outputs[0].Paths["hdf"] = filepath.Join(tmpDir, "dest.hdf")`

   Both `Run()` and `CopyHdf5Dataset` read `Paths["hdf"]` **raw** (no
   `GetAbsolutePath` store-root prepending), so a relative path would resolve
   against the test CWD and not be found.
4. Build `pm := &cc.PluginManager{Payload: payload}`,
   `pm.IOManager.SetParent(&pm.IOManager)`, and for each action
   `pm.Actions[i].IOManager.SetParent(&pm.IOManager)`.
5. Construct the runner:
   `HdftoHdfDatasetAction{ActionRunnerBase: cc.ActionRunnerBase{ActionName:
   "hdf-to-hdf", Action: pm.Actions[0], PluginManager: pm}}`.
6. Call `Run()`.

### Non-tautology note

Before calling `CopyHdf5Dataset`, the test overwrites **row 0, col 0** of the
destination dataset with a sentinel value (`9999.0` as `float32`) using the
`go-hdf5` write API. After the copy, the test asserts that row 0, col 0 of the
destination equals the **source's** row 0, col 0 (not `9999.0`). This proves
the write happened and was not a no-op.

Concretely:
```
before:  dest[0][0] = 9999.0   (sentinel)
after:   dest[0][0] == src[0][0]   (asserted with 1e-6 relative tolerance)
```

---

## Test cases

### `fixture` — `CopyHdf5Dataset` (direct, no `PluginManager`)

- **`TestCopyHdf5Dataset_Success`** — primary coverage.
  - Stage `src.hdf` and `dest.hdf` (identical bytes) in `t.TempDir()`.
  - Overwrite `dest[0][0]` with `9999.0f`.
  - Read the source's full dataset into a golden slice.
  - Call `CopyHdf5Dataset(srcAbs, srcDataPath, destAbs, destDataPath)`.
  - Assert:
    - returns `nil`.
    - After re-opening `dest.hdf`, the full dataset bytes equal the golden
      (every cell within `1e-6` relative).
    - `dest[0][0] != 9999.0` (the sentinel was overwritten — non-tautology).

- **`TestCopyHdf5Dataset_ColMismatch`** — error path.
  - Build a synthetic src with shape `{4, 3}` (3 cols) and a synthetic dest
    with shape `{4, 5}` (5 cols) using `go-hdf5` (see "Synthetic data").
  - Call `CopyHdf5Dataset`.
  - Assert: error is non-nil and contains
    `"source column count doesnt equal dest column count"`.

- **`TestCopyHdf5Dataset_RowMismatch`** — error path.
  - Build a synthetic src with shape `{4, 3}` (4 rows) and a synthetic dest
    with shape `{6, 3}` (6 rows).
  - Call `CopyHdf5Dataset`.
  - Assert: error is non-nil and contains
    `"source row count doesnt equal dest row count"`.

- **`TestCopyHdf5Dataset_SrcNotExists`** — error path.
  - Call `CopyHdf5Dataset("/nonexistent/path.hdf", "DATA", destAbs, "DATA")`.
  - Assert: error is non-nil (raw HDF5 open error).

- **`TestCopyHdf5Dataset_DestNotExists`** — error path.
  - Call `CopyHdf5Dataset(srcAbs, "DATA", "/nonexistent/path.hdf", "DATA")`.
  - Assert: error is non-nil (raw HDF5 open error).

### `fixture` — `Run()` adapter (one test + subtests)

- **`TestHdfToHdfRun_Adapter`** — wires the `cc.PluginManager` from the
  on-disk payload, stages the files, calls `Run()`, and asserts `Run()`
  returns `nil` and the dest file was modified. **Do not assert on the
  copied values** — that is `CopyHdf5Dataset`'s job, already covered above.
  - Subtests for data-source resolution error paths (no HDF5 data needed):
    - `missing src` — remove the input named `"src"` from the payload;
      assert `Run()` error contains `"missing input datasource named src"`.
    - `missing dest` — remove the output named `"dest"` from the payload;
      assert `Run()` error contains `"missing output source named dest"`.
    - `datapath length mismatch` — set `src.DataPaths` to have 1 entry and
      `dest.DataPaths` to have 2 entries; assert `Run()` error contains
      `"src and dest datapath lengths do not match"`.

---

## Synthetic data (for error-path tests)

Build at test setup with the `github.com/usace-cloud-compute/go-hdf5` library
(a `buildSyntheticHdf(t, path, rows, cols, data []float32)` helper writing into
`t.TempDir()`).

```
func buildSyntheticHdf(t *testing.T, path, dataPath string, rows, cols int, data []float32) string
```

- `f, err := hdf5.CreateFile(path, hdf5.F_ACC_TRUNC)`
- Create nested groups for `dataPath` (use the same path constant
  `h5toH5SrcDataPath` for consistency, or a simple `"DATA"` path — the
  dimension check is shape-based, not path-based).
- `dspace, err := hdf5.CreateSimpleDataspace([]uint{uint(rows), uint(cols)},
  []uint{uint(rows), uint(cols)})`
- `ds, err := f.CreateDataset(dataPath, hdf5.T_NATIVE_FLOAT, dspace)`
- `ds.Write(&data)` where `data` is a flat `[]float32` of length `rows*cols`
  (row-major).
- Close `ds`, `dspace`, `f`.

For `TestCopyHdf5Dataset_ColMismatch`: src `{4, 3}`, dest `{4, 5}`.
For `TestCopyHdf5Dataset_RowMismatch`: src `{4, 3}`, dest `{6, 3}`.

---

## Verification matrix

| Concern | Caught by |
|---------|-----------|
| Full dataset copied correctly (all rows × all cols) | `TestCopyHdf5Dataset_Success` golden comparison |
| Copy is a real write, not a no-op | `TestCopyHdf5Dataset_Success` sentinel assertion |
| Column mismatch detected | `TestCopyHdf5Dataset_ColMismatch` |
| Row mismatch detected | `TestCopyHdf5Dataset_RowMismatch` |
| Missing src file returns error | `TestCopyHdf5Dataset_SrcNotExists` |
| Missing dest file returns error | `TestCopyHdf5Dataset_DestNotExists` |
| `Run()` resolves input data source by name `"src"` | `TestHdfToHdfRun_Adapter` (happy path) |
| `Run()` resolves output data source by name `"dest"` | `TestHdfToHdfRun_Adapter` (happy path) |
| Missing `src` data source → error | `TestHdfToHdfRun_Adapter` subtest `missing src` |
| Missing `dest` data source → error | `TestHdfToHdfRun_Adapter` subtest `missing dest` |
| DataPaths length mismatch → error | `TestHdfToHdfRun_Adapter` subtest `datapath length mismatch` |
| `Run()` delegates to `CopyHdf5Dataset` for each DataPaths key | `TestHdfToHdfRun_Adapter` (happy path: dest modified) |

---

## cc-go-sdk construction note

**APIs used by `Run()`:** `GetInputDataSource("src")`, `GetOutputDataSource("dest")`.
Both are **pure in-memory slice lookups** over the `IOManager`'s `Inputs` /
`Outputs` (cc-go-sdk `payload.go:215` `GetInputDataSource`,
`payload.go:220` `GetOutputDataSource`). No store session is needed for the
*lookups* themselves.

However, `Run()` does **not** call any store-backed APIs (`GetReader`,
`GetWriter`, `Get`, `Put`, `Copy`, `CopyFileToRemote`). It passes the raw
`Paths["hdf"]` strings directly to `CopyHdf5Dataset`, which opens the files
itself with `hdf5.OpenFile`. Therefore the `GENERAL.md` Section 4 recipe
(build `pm` from a disk-loaded payload, no `CcStore`, no `CC_*` env) is
**sufficient** without even needing `cc.ConnectStores` for the action to
function — but `cc.ConnectStores` is still called for fidelity (it populates
`Session` the way production does, and is env-free for the `FS` store).

**Wrinkle:** both `Run()` (line 47) and `CopyHdf5Dataset` (lines 57, 65)
read `Paths["hdf"]` **raw** — there is no `GetAbsolutePath` call anywhere in
the production file. The `Run()` adapter test must therefore set
`payload.Inputs[0].Paths["hdf"]` and `payload.Outputs[0].Paths["hdf"]` to
**absolute** staged paths in-memory before building `pm`; otherwise
`hdf5.OpenFile` resolves the relative path against the test CWD
(`actions/link/`) and will not find the file.

**`cc.ConnectStores` dependency:** this requires the `cc-go-sdk` change that
exports `ConnectStores` and `RegisterStoreTypes`. Until that version is
published and the `require` in `go.mod` is bumped, ras-runner uses a local
`replace` directive:
`replace github.com/usace-cloud-compute/cc-go-sdk => /workspaces/cc-go-sdk`.
**Remove the `replace` and bump the `require`** once the SDK version is cut.
Fallback if the SDK bump is unavailable: replicate the connect loop inline
(`cc.DataStoreTypeRegistry.New(storeType)` → assert `ConnectionDataStore` →
`.Connect(ds)` → assign `Session`).

---

## Appendix — self-contained implementation notes

Everything below is verified against the dependency sources at the pinned
versions in `go.mod` (`cc-go-sdk` v0.0.0-20261123142719, `go-hdf5`
v0.0.0-20261118183623). The implementer needs only
`actions/link/hdf-to-hdf.go` plus this section.

### Functions under test (from `hdf-to-hdf.go`)

- `HdftoHdfDatasetAction.Run() error` — adapter; needs a `cc.PluginManager`
  (see construction note above).
- `CopyHdf5Dataset(src, srcdataset, dest, destdataset string) error` —
  **exported**; call directly with plain string arguments. `src` and `dest`
  are file paths opened with `hdf5.OpenFile`; `srcdataset` and `destdataset`
  are HDF5 dataset paths within those files. `dest` is used **as-is** (no
  `MODEL_DIR` prefix — line 63: `destpath := dest`).

### `util.HdfDataset` read API (`go-hdf5` `util/dataset.go`)

- Open a dataset from an open `*hdf5.File`:
  ```go
  ds, err := util.NewHdfDataset(datapath, util.HdfReadOptions{
      Dtype:        reflect.Float32,
      File:         f,
      ReadOnCreate: true,
  })
  ```
- `ds.Dims() []uint` (dims[0]=rows, dims[1]=cols), `ds.Rows() int`,
  `ds.Cols() int`.
- `ds.ReadRow(r int, dest interface{}) error` — `dest` must be a
  `*[]float32` slice **pre-allocated to the full column count**:
  `row := make([]float32, ds.Cols()); ds.ReadRow(i, &row)`.
- To read an entire dataset, loop `ReadRow` and collect, or use
  `ds.ReadColumn(c int, dest *[]float32)`.
- `ds.Close()`.

### `go-hdf5` write API (for synthetic files and the sentinel overwrite)

- `f, err := hdf5.CreateFile(path, hdf5.F_ACC_TRUNC)`
- `f, err := hdf5.OpenFile(path, hdf5.F_ACC_RDWR)` — to open an existing
  file for writing (used to overwrite the sentinel cell).
- Nested groups: create the **full path** in one call —
  `f.CreateGroup("/a/b/c")` works (it creates parents).
- `ds, err := f.CreateDataset(name, hdf5.T_NATIVE_FLOAT, dspace)` for float32.
- `dspace, err := hdf5.CreateSimpleDataspace([]uint{rows, cols},
  []uint{rows, cols})` (2-D).
- `ds.Write(&slice)` where `slice` is a flat `[]float32` of length
  `rows*cols` (row-major).
- `f.OpenDataset(name)` — opens an existing dataset for writing (used by
  `CopyHdf5Dataset` at line 116).
- Close `ds`, `dspace`, `f`.

### `cc.DataStore` / `cc.Payload` structure (verified from SDK source)

- `cc.DataSource` fields: `Name string`, `Paths map[string]string`,
  `DataPaths map[string]string`, `StoreName string`.
- `cc.Payload` embeds `cc.IOManager` and has `Actions []cc.Action`.
- `cc.IOManager` has `Stores []cc.DataStore`, `Inputs []cc.DataSource`,
  `Outputs []cc.DataSource` — note `Inputs` and `Outputs` are slices of
  `cc.DataSource` directly, not `DataSourceOpInput`.
- `cc.Action` embeds its own `cc.IOManager` (action-scoped `Inputs`/`Outputs`
  that can fall back to the parent payload's via `SetParent`).
- `cc.PluginManager{Payload: payload}` + `SetParent` is sufficient for
  `GetInputDataSource` / `GetOutputDataSource`.

### File copy helper (staging)

```go
func copyFile(t *testing.T, src, dest string) {
    t.Helper()
    b, err := os.ReadFile(src)
    if err != nil { t.Fatalf("read %s: %v", src, err) }
    if err := os.WriteFile(dest, b, 0644); err != nil { t.Fatalf("write %s: %v", dest, err) }
}
```

(Mirror the existing `copyFile` in `column-to-bc_test.go`.)

### Build tags & file header

- All tests are `fixture`-tagged (`//go:build fixture`).
- Package: `package actions` (same package as the production file).
- The file lives at `actions/link/hdf-to-hdf_test.go`.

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

    cc "github.com/usace-cloud-compute/cc-go-sdk"
    "github.com/usace-cloud-compute/go-hdf5"
    "github.com/usace-cloud-compute/go-hdf5/util"
)

const h5toH5Dir = "testdata/hdf-to-hdf"

// h5toH5SrcDataPath is the dataset path in src.hdf used by the tests.
// The implementer must inspect src.hdf to find a 2-D float32 dataset and
// record its path here. If the dataset is absent, the test skips.
const h5toH5SrcDataPath = "DATA"  // ← replace with the actual path

// h5toH5DestDataPath is the dataset path in the staged dest.hdf.
// It must be the same shape as h5toH5SrcDataPath.
const h5toH5DestDataPath = "DATA"  // ← same as src

func requireFixture(t *testing.T, name string) string {
    t.Helper()
    p := filepath.Join(h5toH5Dir, name)
    if _, err := os.Stat(p); err != nil {
        t.Skipf("fixture %s not found: %v", name, err)
    }
    return p
}

func copyFile(t *testing.T, src, dest string) { /* ... */ }

// readFullDataset reads the entire 2-D float32 dataset at datapath from path.
func readFullDataset(t *testing.T, path, datapath string) ([]float32, int, int) {
    t.Helper()
    f, err := hdf5.OpenFile(path, hdf5.F_ACC_RDONLY)
    if err != nil { t.Fatalf("open %s: %v", path, err) }
    defer f.Close()
    ds, err := util.NewHdfDataset(datapath, util.HdfReadOptions{
        Dtype: reflect.Float32, File: f, ReadOnCreate: true,
    })
    if err != nil { t.Fatalf("open dataset %s: %v", datapath, err) }
    defer ds.Close()
    rows, cols := ds.Rows(), ds.Cols()
    data := make([]float32, rows*cols)
    for i := 0; i < rows; i++ {
        row := make([]float32, cols)
        if err := ds.ReadRow(i, &row); err != nil {
            t.Fatalf("ReadRow(%d): %v", i, err)
        }
        copy(data[i*cols:(i+1)*cols], row)
    }
    return data, rows, cols
}

// overwriteCell opens path RW and sets the cell at (row, col) of datapath to val.
func overwriteCell(t *testing.T, path, datapath string, row, col int, val float32) {
    t.Helper()
    // open with F_ACC_RDWR, OpenDataset, Write a single-element slice
    // (use a full row rewrite or a partial write via the Dataset API)
}

func buildSyntheticHdf(t *testing.T, path, dataPath string, rows, cols int, data []float32) string {
    t.Helper()
    // CreateFile, CreateGroup, CreateDataset, Write, Close
}

func TestCopyHdf5Dataset_Success(t *testing.T) {
    srcPath := requireFixture(t, "src.hdf")
    tmpDir := t.TempDir()
    absSrc := filepath.Join(tmpDir, "src.hdf")
    absDest := filepath.Join(tmpDir, "dest.hdf")
    copyFile(t, srcPath, absSrc)
    copyFile(t, srcPath, absDest)

    // golden: read the source dataset
    golden, rows, cols := readFullDataset(t, absSrc, h5toH5SrcDataPath)

    // non-tautology: overwrite dest[0][0] with sentinel
    overwriteCell(t, absDest, h5toH5DestDataPath, 0, 0, 9999.0)

    if err := CopyHdf5Dataset(absSrc, h5toH5SrcDataPath, absDest, h5toH5DestDataPath); err != nil {
        t.Fatalf("CopyHdf5Dataset: %v", err)
    }

    // verify: dest dataset == golden (all cells)
    after, _, _ := readFullDataset(t, absDest, h5toH5DestDataPath)
    for i := range golden {
        if after[i] != golden[i] {
            t.Fatalf("cell %d: got %v want %v", i, after[i], golden[i])
        }
    }
    // sentinel was overwritten
    if after[0] == 9999.0 {
        t.Fatal("dest[0][0] still holds sentinel 9999; copy did not happen")
    }
}

func TestCopyHdf5Dataset_ColMismatch(t *testing.T) {
    tmpDir := t.TempDir()
    srcData := make([]float32, 4*3)  // 4x3
    destData := make([]float32, 4*5) // 4x5
    for i := range srcData  { srcData[i]  = float32(i) }
    for i := range destData { destData[i] = float32(i) }
    srcPath  := buildSyntheticHdf(t, filepath.Join(tmpDir, "src.hdf"),  h5toH5SrcDataPath, 4, 3, srcData)
    destPath := buildSyntheticHdf(t, filepath.Join(tmpDir, "dest.hdf"), h5toH5DestDataPath, 4, 5, destData)
    err := CopyHdf5Dataset(srcPath, h5toH5SrcDataPath, destPath, h5toH5DestDataPath)
    if err == nil { t.Fatal("expected column mismatch error, got nil") }
    if !strings.Contains(err.Error(), "source column count doesnt equal dest column count") {
        t.Fatalf("error = %q, want it to contain the column mismatch string", err.Error())
    }
}

func TestCopyHdf5Dataset_RowMismatch(t *testing.T) {
    // same pattern: src 4x3, dest 6x3
}

func TestCopyHdf5Dataset_SrcNotExists(t *testing.T) {
    tmpDir := t.TempDir()
    destData := make([]float32, 4*3)
    destPath := buildSyntheticHdf(t, filepath.Join(tmpDir, "dest.hdf"), h5toH5DestDataPath, 4, 3, destData)
    err := CopyHdf5Dataset("/nonexistent/src.hdf", "DATA", destPath, "DATA")
    if err == nil { t.Fatal("expected error for missing src, got nil") }
}

func TestCopyHdf5Dataset_DestNotExists(t *testing.T) {
    srcPath := requireFixture(t, "src.hdf")
    err := CopyHdf5Dataset(srcPath, h5toH5SrcDataPath, "/nonexistent/dest.hdf", h5toH5DestDataPath)
    if err == nil { t.Fatal("expected error for missing dest, got nil") }
}

func TestHdfToHdfRun_Adapter(t *testing.T) {
    // 1. Load payload-hdf-to-hdf
    // 2. cc.RegisterStoreTypes(); cc.ConnectStores(&payload.Stores)
    // 3. Stage src.hdf and dest.hdf in tmpDir (copy src.hdf → both)
    // 4. Overwrite dest[0][0] with sentinel
    // 5. Set payload.Inputs[0].Paths["hdf"] and payload.Outputs[0].Paths["hdf"] to absolute paths
    // 6. Build pm, construct HdftoHdfDatasetAction
    // 7. Call Run(); assert nil
    // 8. Assert dest file was modified (mtime or bytes)
    // Subtests: missing src, missing dest, datapath length mismatch
}
```

### What the implementer does NOT need to read

The rest of `actions/`, `ras/`, `fragilitycurve/`, other test files (except
to copy the `copyFile` and `requireFixture` patterns from
`column-to-bc_test.go`), or the cc-go-sdk internals (the construction +
wrinkle are stated above). The only production file to read is
`actions/link/hdf-to-hdf.go`.
