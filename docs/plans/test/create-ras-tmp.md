# Test plan — `create-ras-tmp_test.go`

> **Read `docs/plans/test/GENERAL.md` first.** It holds the shared context this
> plan assumes: the testing tiers, the `MODEL_DIR` override (Section 2 Change A),
> the skip helpers (Section 2 Change B), the cc-go-sdk `PluginManager`
> construction (Section 4, including the exported `cc.ConnectStores` and the
> `go.mod` `replace` policy), the test-data spec (Section 5), and the CI/env
> setup. This file is self-contained for everything *specific* to the
> create-ras-tmp test.

- **Test file:** `actions/utils/create-ras-tmp_test.go` — **new**
- **Package:** `package utils` (same package as the action — required, because
  `MakeRasHdfTmp` is unexported).
- **Production file under test:** `actions/utils/create-ras-tmp.go` (the *only*
  production file the implementer needs to read, in addition to this plan +
  `GENERAL.md`).
- **Fixtures:** `actions/utils/testdata/create-ras-tmp/` (committed; see Section
  "Fixtures" below).

---

- **Self-contained for the `unit` tier.** `MakeRasHdfTmp` is a pure HDF5→HDF5
  transform that touches **no** `cc-go-sdk`: it opens a source file, opens/creates
  a destination under `MODEL_DIR`, copies three top-level groups, and copies four
  scalar root attributes. It is tested **directly** with committed source
  fixtures (a full source plus two trimmed variants for the error paths) and a
  `t.TempDir()` `MODEL_DIR`. The `Run()` method is a thin *adapter* (parse
  attributes → build the local source path → delegate to `MakeRasHdfTmp` →
  optionally `CopyFileToRemote`); it is the only piece that wires in the SDK,
  and it gets **one** `integration` test scoped to adapter concerns (wiring + the
  remote copy), **not** the group/attribute content (already covered in `unit`).
  **No production refactor is needed** — the transform is already isolated in
  `MakeRasHdfTmp`.

**How the action works (verified from source):**

`CreateRasTmpAction.Run()` (`actions/utils/create-ras-tmp.go`):
- Reads four attributes:
  - `src` — **string, required** (`Attributes.GetString`). The **file name** of
    the source HDF5; it is *not* resolved through the IOManager — `Run` builds
    `src_local_path = actions.MODEL_DIR + "/" + src` directly.
  - `local_dest` — **string, required** (`Attributes.GetString`). The **file
    name** of the created temp file, written under `MODEL_DIR`.
  - `save_to_remote` — **string, optional, default `"false"`**
    (`GetStringOrDefault`); parsed with `strconv.ParseBool`.
  - `remote_dest` — **string, optional, default `""`** (`GetStringOrDefault`).
    The **output data-source name** used only when `save_to_remote` is true.
- Error strings (assert with `strings.Contains`):
  - missing `src` → `"action attributes do not include a src"`
    (`GetString` fails with `"Attribute src is not in the payload"`).
  - missing `local_dest` → `"action attributes do not include a local_dest"`.
  - unparseable `save_to_remote` → `"could not parse save_to_remote to bool"`.
  - `save_to_remote` true and `remote_dest` empty → `"user requested to save tmp
    file remotely but provided no output destination name"`.
  - `MakeRasHdfTmp` failure → `"failed to create a blank temp file: %s"`.
  - `CopyFileToRemote` failure → `"failed to copy file to remote location: %s"`.
- The constant `srcRasTempPath = "default"` is the `DsPathKey` passed to
  `CopyFileToRemote` (the path key under the output DS whose `Paths["default"]`
  is the remote destination).

`MakeRasHdfTmp(src string, local_dest string) error` — **unexported**, callable
because the test is in `package utils`:
- `src` is read **raw** (opened with `hdf5.OpenFile(src, F_ACC_RDONLY)`); pass an
  **absolute** path.
- `local_dest` is a **bare file name**, resolved internally as
  `actions.MODEL_DIR + "/" + local_dest`.
- **Create-or-open dest:** `os.Stat(destpath)`; if it does not exist,
  `hdf5.CreateFile(destpath, F_ACC_EXCL)` (a second run with the same name would
  fail `F_ACC_EXCL` — so each test must use a fresh temp dir / dest name);
  otherwise `hdf5.OpenFile(destpath, F_ACC_RDWR)`.
- **Copies exactly three top-level groups** from `src` to dest, verbatim
  (`srcfile.CopyTo(name, destfile, name)`), in the order of the package-level
  `RasTmpDatasets = ["Geometry", "Plan Data", "Event Conditions"]`. Each `CopyTo`
  error is returned immediately (so a **missing group is a hard error**).
- **Copies up to four scalar root attributes** (only if present on the source
  root group, in order): `["File Type", "File Version", "Projection",
  "Units System"]`. Each is read as a string
  (`attr.Read(&s, hdf5.T_GO_STRING)`), then re-created on the dest root group as
  a variable-length C1 string (`hdf5.T_C_S1`, scalar dataspace) and written. A
  source attribute **absent** on the dest is simply skipped (no error).
- Returns `nil` on success.

**Tier / tag split:**
- `unit` — `MakeRasHdfTmp` direct tests. Pure logic, no `cc.PluginManager`, no
  CC env. Needs the HDF5 C library (rides on `hdf5-base` in CI). This is where
  all the real coverage is.
- `integration` — the single `Run()` adapter test. Exercises attribute parsing +
  the store-backed `CopyFileToRemote` against an `FS`/BlockFS store. Same HDF5
  requirement. (Per `GENERAL.md` Section 1, `integration` is manual/dev-box only;
  the `unit` tier is the CI gate.)

**Fixtures:**

- `src.hdf` — a **source RAS geometry-style HDF5** that contains all three
  top-level groups `Geometry`, `Plan Data`, `Event Conditions`, and carries the
  four root attributes `File Type`, `File Version`, `Projection`, `Units System`
  as strings. Committed: `actions/utils/testdata/create-ras-tmp/src.hdf` —
  extracted from `testData/lewisville.p01.tmp.hdf` (real HEC-RAS 6.4.1 plan/TMP
  file) with `h5copy -p`, ~140 KB, containing all three groups with
  representative subtrees (real compound datatypes, variable-length datasets) and
  all four root attributes with distinct values (`File Type="HEC-RAS Geometry"`,
  `File Version="HEC-RAS 6.4.1 June 2023"`, `Projection="Projected (Meters)"`,
  `Units System="English"`). Verified readable via the production `T_GO_STRING`
  read path. **Use this** for the happy-path tests and the integration adapter
  test (copy into `t.TempDir()` first — never read the committed file in place).
  Provenance + rebuild steps: the README in the same directory.
- `src-missing-group.hdf` — a committed trimmed variant of `src.hdf` **lacking
  the `Event Conditions` group** (everything else identical). Generated once
  with a tiny C helper using the HDF5 C API `H5Ldelete` (the `h5delete` CLI in
  HDF5 2.2 is a whole-file deleter, not an object deleter). Used by
  `TestMakeRasHdfTmp_MissingGroupErrors`.
- `src-missing-attr.hdf` — a committed trimmed variant of `src.hdf` **lacking the
  `Units System` root attribute** (the other three attributes and all three
  groups remain). Generated once with a tiny C helper using the HDF5 C API
  `H5Adelete`. Used by `TestMakeRasHdfTmp_MissingAttributeSkipped`.

  > **Why committed variants instead of in-test building:** the pinned `go-hdf5`
  > has no delete API (no `H5Ldelete`/`H5Adelete` bindings), so the source cannot
  > be trimmed *in Go*. The HDF5 **C API** does, so the two trimmed fixtures are
  > produced by a small one-off C program as committed artifacts — the same
  > provenance path as `src.hdf` itself (see the fixture README for the exact
  > rebuild steps, including the C helper source). This means the test needs
  > **no in-test HDF5 write path at all** (no cgo `writeScalarStringAttr`
  > helper, no `Attribute.Write` workaround): the test only *reads* committed
  > fixtures and asserts on the destination.

- **Non-tautology note:** `MakeRasHdfTmp` *creates* the dest (it starts empty),
  so "the dest now has the groups" is itself proof of the copy — there is no
  pre-existing dest data to confuse it with. To make the *attribute* assertion
  non-tautological, the source attributes already carry **distinct values** (see
  `src.hdf` above), so assert each dest value equals the matching source value,
  not just "attribute present".
- `payload-create-ras-tmp` — a `cc.Payload` JSON for the `integration` `Run()`
  test. **Author it** (no existing payload references `create-ras-tmp`). Shape:
  - `stores`: one `FS` store, e.g. `{ "name": "store", "store_type": "FS",
    "parameters": { "root": "<storeRoot>" } }`.
  - `outputs`: one DS `{ "name": "remote_out", "store": "store",
    "paths": { "default": "out.p04.tmp.hdf" } }` (the `remote_dest` target; the
    `DsPathKey` is the constant `"default"`).
  - `actions[0]`: `{ "type": "create-ras-tmp", "attributes": { "src":
    "src.hdf", "local_dest": "out.p04.tmp.hdf", "save_to_remote": "true",
    "remote_dest": "remote_out" } }`.
  - The `FS` store's `root` (`parameters.root`) must point at the **store
    staging dir** where the remote copy will land. Because `Connect` for `FS`
    reads `parameters.root` at connect time, set this to an **absolute** path
    (the `t.TempDir()` store root) **in-memory** after decoding, before
    `cc.ConnectStores` — mirroring the `GENERAL.md` Section 4 raw-path wrinkle.

**Setup (shared helpers):**
- Resolve fixtures relative to the package dir: `dir := "testdata/create-ras-tmp"`.
  Skip if the committed `src.hdf` is absent (defensive).
- `unit` `MakeRasHdfTmp` tests: `modelDir := t.TempDir()`;
  `t.Setenv("MODEL_DIR", modelDir)`. Use an **absolute** source path (the
  committed fixture path, copied into a `t.TempDir()` first).
- The `integration` `Run()` test:
  1. Decode `payload-create-ras-tmp` → `cc.Payload` (load from disk — **no
     `CcStore`, no `InitPluginManager`, no `CC_*` env**).
  2. **Stage the source file** at `<modelDir>/src.hdf` (the `Run` code opens
     `MODEL_DIR/src` raw).
  3. **Connect the payload's stores** with `cc.ConnectStores(&payload.Stores)`
     (`GENERAL.md` Section 4). The `FS`/BlockFS connect is env-free
     (`Connect` reads `parameters.root` only). Set
     `payload.Stores[0].Parameters["root"] = <absolute storeRoot>` in-memory
     first (raw-path wrinkle).
  4. Build `pm := &cc.PluginManager{Payload: payload}`,
     `pm.IOManager.SetParent(&pm.IOManager)`, and for each action
     `pm.Actions[i].IOManager.SetParent(&pm.IOManager)`; then
     `CreateRasTmpAction{ActionRunnerBase: cc.ActionRunnerBase{ActionName:
     "create-ras-tmp", Action: pm.Actions[0], PluginManager: pm}}`.

**Test cases:**

*`unit` — `MakeRasHdfTmp` (direct, no `PluginManager`):*
- `TestMakeRasHdfTmp_CopiesGroups` — **primary coverage.** Copy the committed
  `src.hdf` into a `t.TempDir()` as the source (use an absolute path); call
  `MakeRasHdfTmp(absSrcPath, "tmp.hdf")` with `MODEL_DIR=modelDir`. Re-open
  `modelDir/tmp.hdf` and assert:
  - `Geometry`, `Plan Data`, `Event Conditions` all **exist** (`LinkExists`).
  - a real dataset under each group is present in dest (e.g.
    `Geometry/Structures/Attributes`, `Plan Data/Breach Data/Names`,
    `Event Conditions/Meteorology/Attributes` — confirm `LinkExists` at those
    paths in the dest).
  - `Plan Data/Plan Information` (an attribute-only group) exists in dest.
  - a group **not** in `RasTmpDatasets` is **absent** in dest: enumerate the
    dest's top-level links and assert the set equals `RasTmpDatasets` (the
    committed source itself has no extra top-level group, so any extra link in
    the dest is a copy bug).
- `TestMakeRasHdfTmp_CopiesRootAttributes` — source root carries the four
  attributes with distinct values. After the call, for each of `File Type`,
  `File Version`, `Projection`, `Units System`: dest root
  `AttributeExists(name)` is true and the read value equals the source value
  (read back as a string, compare). Non-tautological because values differ.
- `TestMakeRasHdfTmp_MissingAttributeSkipped` — use the committed
  `src-missing-attr.hdf` (all three groups present, but only three root
  attributes — `Units System` omitted). Call; assert `MakeRasHdfTmp` returns
  `nil` and the other three attributes are copied, the missing one is absent.
  (Pins the "only-if-present" behavior.)
- `TestMakeRasHdfTmp_MissingGroupErrors` — use the committed
  `src-missing-group.hdf` (lacks the `Event Conditions` group). Assert the
  returned error is non-nil (the `CopyTo` for the missing group fails).
- `TestMakeRasHdfTmp_DestOverwrite` — pre-create `modelDir/tmp.hdf` as an empty
  valid HDF5 (so `os.Stat` finds it → the `OpenFile(F_ACC_RDWR)` branch). Call;
  assert `nil` and the three groups are present (exercises the create-or-open
  else-branch, lines 90–102).

*`integration` — `Run()` adapter (one test, thin):*
- `TestCreateRasTmpRun_Adapter` — decode the payload, stage `src.hdf` in
  `MODEL_DIR`, set the store `root` absolute, `ConnectStores`, build `pm`, call
  `Run()`. Assert:
  - `Run()` returns `nil`.
  - `MODEL_DIR/out.p04.tmp.hdf` **exists** (the temp was created locally).
  - `<storeRoot>/out.p04.tmp.hdf` **exists** (the remote copy landed — proves
    `CopyFileToRemote` against the `FS` store). **Do not** re-assert group/attr
    content here — that is `MakeRasHdfTmp`'s job, already covered in `unit`.
  - Subtests for attribute validation (no HDF5 data needed, fail before any
    file I/O):
    - no `src` attr → `Run()` error contains `"action attributes do not include a src"`.
    - no `local_dest` attr → `"action attributes do not include a local_dest"`.
    - `save_to_remote: "maybe"` → `"could not parse save_to_remote to bool"`.
    - `save_to_remote: "true"` and no `remote_dest` → `"user requested to save tmp
      file remotely but provided no output destination name"`.

**Error-path sources (missing group / missing attribute):** the pinned
`go-hdf5` has **no delete API** (no `H5Ldelete`/`H5Adelete` bindings), so the
source cannot be trimmed in Go. The two trimmed variants are therefore
**committed fixtures** — `src-missing-group.hdf` and `src-missing-attr.hdf` —
generated once with a tiny C helper using the HDF5 C API (`H5Ldelete` for the
group, `H5Adelete` for the attribute), documented in the fixture README
alongside `src.hdf`'s provenance (the README has the full C helper source +
rebuild commands). The tests just copy the relevant fixture into a
`t.TempDir()` and assert. **No in-test HDF5 write path, no cgo helper, no
`Attribute.Write` workaround** — the test only reads committed fixtures and
asserts on the destination.

  > Note: the `h5delete` CLI in HDF5 2.2 is a *whole-file* deleter (a wrapper
  > around `H5Fdelete`), **not** an object deleter — it cannot remove a single
  > group or attribute. Do not use it for this purpose; use the C helper in the
  > fixture README.

**Verification matrix:**

| Concern | Caught by |
|---|---|
| Only the three `RasTmpDatasets` copied | `TestMakeRasHdfTmp_CopiesGroups` (three present + a non-listed group absent) |
| Group contents copied, not just names | `TestMakeRasHdfTmp_CopiesGroups` (marker dataset `LinkExists` in dest) |
| Four root attributes copied with correct values | `TestMakeRasHdfTmp_CopiesRootAttributes` |
| Missing source attribute is skipped (no error) | `TestMakeRasHdfTmp_MissingAttributeSkipped` |
| Missing required group is a hard error | `TestMakeRasHdfTmp_MissingGroupErrors` |
| Create-vs-open dest both work | `TestMakeRasHdfTmp_CopiesGroups` (create) + `TestMakeRasHdfTmp_DestOverwrite` (open-existing) |
| `MODEL_DIR` override respected | every `unit` test (dest staged in temp dir via env override) |
| Attribute parsing + required/default handling | `TestCreateRasTmpRun_Adapter` subtests |
| `save_to_remote` remote copy lands in the store | `TestCreateRasTmpRun_Adapter` (store file exists) |
| `local_dest`/`src` resolved under `MODEL_DIR` | `TestCreateRasTmpRun_Adapter` (local temp exists at `MODEL_DIR/out.p04.tmp.hdf`) |

**cc-go-sdk construction (verified — no open spike):** a
`&cc.PluginManager{Payload: payload}` + `SetParent` is **sufficient** for the
*lookups* `Run()` performs — `GetInputDataSource`/`GetStore`/`GetDataSource` are
pure in-memory slice lookups over the `IOManager` (cc-go-sdk `payload.go`). **BUT
`Run()` also calls `CopyFileToRemote`, which is store-backed**: it resolves the
output DS, then `store, _ := im.GetStore(storeName)`, then
`store.Session.(FileDataStore)` and writes via `GetFilestore().PutObject`. So the
`Run()` adapter test **must** connect the payload's `FS` store with
`cc.ConnectStores(&payload.Stores)` so `Session` is populated (the `GENERAL.md`
Section 4 "no session" shortcut does **not** apply to the remote-copy path).
The `FS`/BlockFS connect is env-free (`Connect` reads `parameters.root` only),
so no `CC_*` env is needed — but `parameters.root` must be set to an **absolute**
store dir before connecting.

**`cc.ConnectStores` dependency:** requires the `cc-go-sdk` change that exports
`ConnectStores`. Until that version is published and the `require` in `go.mod` is
bumped, ras-runner uses a local `replace` directive:
`replace github.com/usace-cloud-compute/cc-go-sdk => /workspaces/cc-go-sdk`.
**Remove the `replace` and bump the `require`** once the SDK version is cut.
Fallback if the SDK bump is unavailable: replicate the connect loop inline
(`cc.DataStoreTypeRegistry.New(storeType)` → assert `ConnectionDataStore` →
`.Connect(ds)` → assign `Session`).

**Optional hardening (separate task, not part of this test plan):**
- `Run()` builds `MODEL_DIR/src` directly instead of resolving the source through
  the IOManager, so the source file must already sit in `MODEL_DIR`. Consider
  resolving `src` via `GetAbsolutePath`/`GetReader` so it can live in the input
  store. File as a note; do not fold into the test implementation.
- The remote-copy assertion reads a file out of the store dir; if a future change
  switches the store type, this test must be re-verified (it is `FS`-specific).
- The pinned `go-hdf5` `Attribute.Write` string case is broken for fixed-length
  `C_S1` datatypes (it passes `&C.char*` — a pointer to a pointer — to
  `H5Awrite`). This does **not** affect this test (the test never writes HDF5
  attributes in Go), but it is a dependency bug worth an upstream fix. Filed here
  so it is not rediscovered later.

---

**Appendix A — self-contained implementation notes (no need to read other code).**
Everything below is verified against the dependency sources at the pinned
versions in `go.mod` (`go-hdf5 v0.0.0-20261118183623`,
`cc-go-sdk v0.0.0-20261123142719` via `replace`). The implementer needs only
`actions/utils/create-ras-tmp.go` plus this section.

*Functions under test (from `create-ras-tmp.go`):*
- `MakeRasHdfTmp(src string, local_dest string) error` — **unexported**; the test
  is in `package utils`, so it is callable. `src` must be an **absolute** path
  (opened raw). `local_dest` is a **bare file name**, resolved internally as
  `actions.MODEL_DIR + "/" + local_dest`.
- `CreateRasTmpAction.Run() error` — adapter; needs a `cc.PluginManager` (see
  construction note above).
- Package-level `RasTmpDatasets = []string{"Geometry", "Plan Data", "Event
  Conditions"}` — the exact group list; the test should reference this constant
  (or assert against it) rather than hardcoding, so a change to the list is
  caught.

*`go-hdf5` read API (for the assertions):*
- Open a file: `f, err := hdf5.OpenFile(path, hdf5.F_ACC_RDONLY)`.
- Group existence: `f.LinkExists(name string) bool` (on `*File` and `*Group` —
  both embed `CommonFG`). For a nested check, `g, _ := f.OpenGroup(name)` then
  `g.LinkExists(child)`.
- Root attributes: `rg, err := f.OpenGroup("/")` (the root group); then
  `rg.AttributeExists(name) bool`, `a, err := rg.OpenAttribute(name)`, and
  `a.Read(&s, hdf5.T_GO_STRING)` where `var s string` reads the scalar string
  back. (This mirrors the production read path, which also uses `T_GO_STRING`.)
- Close everything (`rg.Close()`, `a.Close()`, `f.Close()`) to avoid HDF5 handle
  leaks across tests.

*Building the source / synthetic fixtures:* **not needed in-test.** The three
source fixtures (`src.hdf`, `src-missing-group.hdf`, `src-missing-attr.hdf`) are
all committed and generated once — `src.hdf` via `h5copy -p` (see its README),
the two trimmed variants via a tiny C helper using the HDF5 C API `H5Ldelete`/
`H5Adelete` (see the fixture README for the C helper source + rebuild commands).
The test only reads them. This is intentional: the pinned `go-hdf5` has no
delete API, and its `Attribute.Write` string case is broken for fixed-length
`C_S1`, so any in-test write path would require a cgo workaround. Committed
fixtures avoid that entirely.

*`cc.DataStore` / payload notes:*
- The `FS` store type constant is `cc.FSB` (`"FS"`); `S3` is `cc.FSS3`.
- For the adapter test the payload must carry the `FS` store (so
  `CopyFileToRemote`'s `store.Session.(FileDataStore)` type-assert succeeds and
  the write goes to the local store dir).

*File copy / staging helper:*
  ```go
  func copyFile(t *testing.T, src, dest string) {
      t.Helper()
      b, err := os.ReadFile(src)
      if err != nil { t.Fatalf("read %s: %v", src, err) }
      if err := os.WriteFile(dest, b, 0644); err != nil { t.Fatalf("write %s: %v", dest, err) }
  }
  ```
  (Mirror the existing `copyFile` in `ras-extract-action_test.go`.)

*Build tags & file header:*
  - The `unit` and `integration` tests can live in the same file. If the team
    wants `go test -tags unit` to skip the SDK-dependent adapter test, split into
    `create-ras-tmp_unit_test.go` (`//go:build unit`) and
    `create-ras-tmp_integration_test.go` (`//go:build integration`). Both are in
    `package utils`.
  - The `MakeRasHdfTmp` tests are the `unit` tier; the `Run()` adapter test is
    `integration`.

*Minimal skeleton (the shape, not the full implementation):*
  ```go
  //go:build unit
  package utils

  import (
      "os"
      "path/filepath"
      "testing"

      "github.com/usace-cloud-compute/go-hdf5"
  )

  const crtSrcDir = "testdata/create-ras-tmp"

  var wantGroups = RasTmpDatasets // {"Geometry","Plan Data","Event Conditions"}
  var wantAttrs  = []string{"File Type", "File Version", "Projection", "Units System"}

  func openAndCheck(t *testing.T, path string) *hdf5.File {
      t.Helper()
      f, err := hdf5.OpenFile(path, hdf5.F_ACC_RDONLY)
      if err != nil { t.Fatalf("open %s: %v", path, err) }
      return f
  }

  func TestMakeRasHdfTmp_CopiesGroups(t *testing.T) {
      modelDir := t.TempDir()
      t.Setenv("MODEL_DIR", modelDir)
      src := filepath.Join(t.TempDir(), "src.hdf")
      copyFile(t, filepath.Join(crtSrcDir, "src.hdf"), src) // committed fixture
      if err := MakeRasHdfTmp(src, "tmp.hdf"); err != nil {
          t.Fatalf("MakeRasHdfTmp: %v", err)
      }
      f := openAndCheck(t, filepath.Join(modelDir, "tmp.hdf"))
      defer f.Close()
      for _, g := range wantGroups {
          if !f.LinkExists(g) { t.Errorf("group %q not copied", g) }
      }
      if f.LinkExists("Results") { t.Errorf("non-listed group %q should not be copied", "Results") }
      // assert marker dataset under each group exists in dest
  }

  func TestMakeRasHdfTmp_CopiesRootAttributes(t *testing.T) { /* read back each attr,
      assert value == source value (distinct per attr) */ }

  func TestMakeRasHdfTmp_MissingAttributeSkipped(t *testing.T) {
      modelDir := t.TempDir()
      t.Setenv("MODEL_DIR", modelDir)
      src := filepath.Join(t.TempDir(), "src.hdf")
      copyFile(t, filepath.Join(crtSrcDir, "src-missing-attr.hdf"), src) // committed trimmed fixture
      if err := MakeRasHdfTmp(src, "tmp.hdf"); err != nil {
          t.Fatalf("MakeRasHdfTmp: %v", err)
      }
      f := openAndCheck(t, filepath.Join(modelDir, "tmp.hdf"))
      defer f.Close()
      rg, _ := f.OpenGroup("/")
      defer rg.Close()
      // the three present attrs are copied:
      for _, name := range []string{"File Type", "File Version", "Projection"} {
          if !rg.AttributeExists(name) { t.Errorf("attr %q not copied", name) }
      }
      // the missing attr is absent:
      if rg.AttributeExists("Units System") { t.Errorf("attr %q should not be present", "Units System") }
  }

  func TestMakeRasHdfTmp_MissingGroupErrors(t *testing.T) {
      modelDir := t.TempDir()
      t.Setenv("MODEL_DIR", modelDir)
      src := filepath.Join(t.TempDir(), "src.hdf")
      copyFile(t, filepath.Join(crtSrcDir, "src-missing-group.hdf"), src) // committed trimmed fixture
      if err := MakeRasHdfTmp(src, "tmp.hdf"); err == nil {
          t.Fatalf("MakeRasHdfTmp: expected error for missing group, got nil")
      }
  }

  // ... DestOverwrite ...
  ```

*`integration` skeleton (`create-ras-tmp_integration_test.go`, `//go:build
integration`, `package utils`):*
  ```go
  func TestCreateRasTmpRun_Adapter(t *testing.T) {
      payloadBytes, _ := os.ReadFile(filepath.Join(crtSrcDir, "payload-create-ras-tmp"))
      var payload cc.Payload
      if err := json.Unmarshal(payloadBytes, &payload); err != nil { t.Fatalf("payload: %v", err) }

      // stage source file at MODEL_DIR/src.hdf
      modelDir := t.TempDir()
      copyFile(t, filepath.Join(crtSrcDir, "src.hdf"), filepath.Join(modelDir, "src.hdf"))
      t.Setenv("MODEL_DIR", modelDir)

      // raw-path wrinkle: FS store root must be absolute before Connect
      storeRoot := t.TempDir()
      payload.Stores[0].Parameters["root"] = storeRoot

      // connect the payload's FS store (store-backed: CopyFileToRemote needs Session)
      if err := cc.ConnectStores(&payload.Stores); err != nil { t.Fatalf("ConnectStores: %v", err) }

      pm := &cc.PluginManager{Payload: payload}
      pm.IOManager.SetParent(&pm.IOManager)
      for i := range pm.Actions { pm.Actions[i].IOManager.SetParent(&pm.IOManager) }

      runner := CreateRasTmpAction{ActionRunnerBase: cc.ActionRunnerBase{
          ActionName:    "create-ras-tmp",
          Action:        pm.Actions[0],
          PluginManager: pm,
      }}
      if err := runner.Run(); err != nil { t.Fatalf("Run: %v", err) }

      // local temp created:
      if _, err := os.Stat(filepath.Join(modelDir, "out.p04.tmp.hdf")); err != nil {
          t.Fatalf("local temp not created: %v", err)
      }
      // remote copy landed in the store dir:
      if _, err := os.Stat(filepath.Join(storeRoot, "out.p04.tmp.hdf")); err != nil {
          t.Fatalf("remote copy not in store: %v", err)
      }
      // do NOT assert group/attr content here (covered in unit)
      // subtests: no src / no local_dest / bad save_to_remote / save_to_remote w/o remote_dest
  }
  ```

*What the implementer does NOT need to read:* the rest of `actions/`, `ras/`,
`fragilitycurve/`, other test files (except to copy the `copyFile` pattern), or
the cc-go-sdk internals (the construction + the `CopyFileToRemote` store-backed
wrinkle are stated above). The only production file to read is
`actions/utils/create-ras-tmp.go`.
