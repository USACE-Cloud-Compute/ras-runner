# Test plan — `actions/link/update-breach-data_test.go`

> **Read `docs/plans/test/GENERAL.md` first.** It holds the shared context this
> plan assumes: the testing tiers, the `MODEL_DIR` override (Section 2 Change A —
> already implemented in `actions/actions-root.go`), the skip helpers (Change B),
> the cc-go-sdk `PluginManager` construction (Section 4), the test-data spec
> (Section 5), and the CI/env setup. This file is self-contained for everything
> *specific* to the update-breach-data test.

- **Test file:** `actions/link/update-breach-data_test.go` — **replace** (exists;
  currently a stub with stale `/workspaces/cc-ras-runner/...` absolute paths and a
  wrong action type string `"update-file"`-ish `"update-bfile"`; see Header note
  below).
- **Package:** `package actions` (same package as the action). No unexported
  symbols of the action are needed, so `package actions_test` would also work —
  but the sibling test files in this directory are all `package actions` and use
  the shared `copyFile`/`requireFixture` helpers in
  `actions/link/helpers_test.go`; keep the same package for consistency.
- **Production file under test:** `actions/link/update-breach-data.go` (the *only*
  production file the implementer needs to read, in addition to this plan +
  `GENERAL.md`).
- **Fixtures:** real RAS files from `testData/` (see Fixtures below) — the
  b-file and geometry HDF5 are large, so this is a **`fixture`-tagged** plan, not
  a self-contained `testdata/` one.
- **Payload:** `testData/actions/link/update-breach-data/payload` (exists; the
  `cc.Payload` for this action).

> **Note on the existing test file:** the current `update-breach-data_test.go`
> (a) hardcodes `/workspaces/cc-ras-runner/...` absolute paths, (b) sets
> `Action.Type: "update-bfile"` while the registered name is
> `update-breach-bfile`, and (c) only asserts `Run() == nil` with no
> post-condition on the written file. It also names a single-breach
> `Duwamish_17110013.b01` that is not in `testData/`. **Replace it entirely.**

---

## 1. How the action works (verified from source)

Registered action name (from `actions/link/update-breach-data.go` `init()`):

```go
cc.ActionRegistry.RegisterAction("update-breach-bfile", &UpdateBfileAction{})
```

```go
type UpdateBfileAction struct {
    cc.ActionRunnerBase
    ModelDir string
}
```

`Run() error` performs, in order:

1. **Model dir resolution.** If `uba.ModelDir == ""` it falls back to
   `actions.MODEL_DIR` (the env-overridable `var` from `GENERAL.md` Change A).
   **The test always sets `ModelDir` directly on the struct** (it is a public
   field), so the env override is not needed.
2. **`bFile` attribute (required).** `uba.Action.Attributes.GetStringOrFail("bFile")`
   → `bfilePath = fmt.Sprintf("%v/%v", uba.ModelDir, bFileName)`.
   - If `!actions.FileExists(bfilePath)` → return
     `fmt.Errorf("input source %s, was not found in local directory. Run copy-local first", bfilePath)`
     (exact string: `input source <path>, was not found in local directory. Run copy-local first`).
   - `ras.InitBFile(bfilePath)` → on error return
     `fmt.Errorf("failed to initialized and read the b-file")`
     (note: **the underlying error is swallowed** — exact string is the constant
     `failed to initialized and read the b-file`).
3. **`geoHdfFile` attribute (required, via `GetString` → error on missing).**
   `uba.Action.Attributes.GetString("geoHdfFile")` → on error return
   `fmt.Errorf("action attributes do not include a geoHdfFile")`.
   `hdfFilePath = fmt.Sprintf("%v/%v", uba.ModelDir, hdfFileName)`.
   `bf.SetSNetIDToNameFromGeoHDF(hdfFilePath)` → on error return
   `fmt.Errorf("unable to set the snetID from the geohdf: %s", err)`.
   This builds `bf.SNETidToStructName` (map **structure-name (string) → SNetID
   (int)**) from the geometry HDF5's compound dataset at
   `Geometry/Structures/Attributes/` (the `Connection` field is the map key,
   `SnnID` the value). Version dispatch on the root `File Version` attribute
   (contains `"6.6"` or not) is handled inside `ras.ReadSNetIDToNameFromGeoHDF`.
4. **`fcFile` attribute (required, via `GetString` → error on missing).**
   `uba.Action.Attributes.GetString("fcFile")` → on error return
   `fmt.Errorf("action attributes do not include a fcFile")`.
   `fcFilePath = fmt.Sprintf("%v/%v", uba.ModelDir, fcFileName)`.
   `os.ReadFile(fcFilePath)` → on error return
   `fmt.Errorf("unable to read the fcFile: %s", err)`.
   `json.Unmarshal(bytes, &fcResult)` where `fcResult` is a
   `fragilitycurve.ModelResult` → on error return
   `fmt.Errorf("error unmarshaling fragility curve from %s", fcFileName)`
   (note: uses the **attribute** `fcFileName`, not the full path).
5. **Amendment loop.** For each entry in `fcResult.Results`:
   `bf.AmmendBreachElevations(fclr.Name, fclr.FailureElevation)` → **on error the
   action only logs** (`slog.Error("failed to ammend breach elevations", ...)`);
   it does **not** return the error and continues to the next entry. (This is the
   `//@TODO...dont like this` in source.) Consequence: an unknown structure name
   in the fragility JSON is **silent** (logged, not returned). A test asserting
   an error for an unknown location would be wrong; see test
   `TestUpdateBfileAction_Run_SkipsUnknownLocations` below.
6. **Write.** `bf.Write()` → on error return
   `fmt.Errorf("error writing b file: %s", err)`.
   `os.WriteFile(bfilePath, resultBytes, 0600)` → returned as the final error.
   **The b-file is rewritten in place at `bfilePath`** (same file it was read
   from). The action returns `nil` on success; the only observable side effect
   is the modified b-file on disk.

**Attribute inventory (Step 3):**

| Attribute | Getter | Type | Required | Default | Semantics |
|---|---|---|---|---|---|
| `bFile` | `GetStringOrFail` | string | required | — | bare file name, resolved against `ModelDir` |
| `geoHdfFile` | `GetString` | string | required | — | bare file name, resolved against `ModelDir`; must be a real geometry HDF5 |
| `fcFile` | `GetString` | string | required | — | bare file name, resolved against `ModelDir`; JSON per `fragilitycurve.ModelResult` |

**Fragility JSON shape** (`fragilitycurve.ModelResult`, verified from
`fragilitycurve/fragilitycurve.go`):

```go
type FragilityCurveLocationResult struct {
    Name             string  `json:"location"`
    FailureElevation float64 `json:"failure_elevation"`
}
type ModelResult struct {
    Results []FragilityCurveLocationResult `json:"results"`
}
```

JSON: `{"results":[{"location":"<string>","failure_elevation":<float64>}, ...]}`.

**Breach-data write semantics** (verified from `ras/breachData.go` +
`ras/bFile.go`): `AmmendBreachElevations(name, elev)` looks up
`SNETidToStructName[name]` → `targetSNetID`, walks `bf.BfileBlocks` for a
`*BreachData` whose `SNetID == targetSNetID`, and calls
`Breach.UpdateFloat(elev)`, which sets
`BreachDataRows[FailureElevationRowNum][0] = convertFloatToBfileCellValue(elev)`
— i.e. **only the first 8-char cell of the failure-elevation row** of that one
structure is rewritten. `convertFloatToBfileCellValue` rounds to 8 decimals and
formats `%8.8f` (e.g. `100.8782 → "100.8782"`, `999 → "999.0000"`). `bf.Write()`
concatenates all blocks' `ToBytes()` (rows joined by `\n`, cells joined by
`""`) — so the rewritten file is a faithful re-serialization of the in-memory
blocks with exactly one cell changed per successful amendment.

**Branch / error-path inventory (Step 4) — exact strings to assert:**

| # | Condition | Exact error string (assert via `strings.Contains`) |
|---|---|---|
| E1 | `bFile` not present under `ModelDir` | `input source <ModelDir>/<bFile>, was not found in local directory. Run copy-local first` |
| E2 | `ras.InitBFile` fails | `failed to initialized and read the b-file` |
| E3 | `geoHdfFile` attribute missing | `action attributes do not include a geoHdfFile` |
| E4 | `SetSNetIDToNameFromGeoHDF` fails | `unable to set the snetID from the geohdf: ` (prefix; underlying error varies) |
| E5 | `fcFile` attribute missing | `action attributes do not include a fcFile` |
| E6 | `fcFile` not present under `ModelDir` | `unable to read the fcFile: ` (prefix) |
| E7 | `fcFile` is not valid JSON / wrong shape | `error unmarshaling fragility curve from <fcFile>` |
| — | unknown structure name in fragility JSON | **no error** — logged only (silent skip) |

**`cc.PluginManager` API classification (Step 5):** `UpdateBfileAction.Run()`
calls **no** `cc.PluginManager` method at all — it reads only
`uba.Action.Attributes` (a `cc.PayloadAttributes` map on the action) and
`uba.ModelDir` (a plain struct field). There are no `GetStore` /
`GetInputDataSource` / `GetReader` / `Get` / `Put` / `Copy` calls. **This is the
simplest possible adapter**: the `GENERAL.md` Section 4 `PluginManager` recipe
(load payload → `ConnectStores` → `SetParent`) is **not needed** for correctness.
Building `pm` is optional fidelity only (the payload carries no `stores`/
`inputs` that the action uses). The test constructs the runner **directly**
(`UpdateBfileAction{ActionRunnerBase: cc.ActionRunnerBase{...}}`), exactly as the
existing stub and the sibling `update-bfile-skip-dss_test.go` do.

## 2. Testing strategy

**Logic/adapter split (Step 2).** This action has **no pure-logic surface of its
own** to test in isolation: everything it does is delegated to already-covered
`ras`/`fragilitycurve` code —

- `ras.InitBFile` / `bf.Write()` / `BreachData.UpdateFloat` /
  `AmmendBreachElevations` — covered by `ras/bFile_test.go` (see
  `docs/plans/test/bFile.md`);
- `ras.SetSNetIDToNameFromGeoHDF` / `ReadSNetIDToNameFromGeoHDF` — covered by
  `ras/breachData_test.go` / the structuresAttr tests;
- `fragilitycurve.ModelResult` unmarshal — trivial JSON shape.

What is *unique* to `UpdateBfileAction.Run()` is the **wiring**: attribute
parsing, `ModelDir` fallback, path resolution (`ModelDir + "/" + name`), the
file-exists check, the silent-skip-on-amendment-failure behavior, and the
in-place rewrite. So the plan is **adapter-only**: one `fixture`-tagged test
group that drives `Run()` end-to-end and asserts on the written file (the action
returns only `nil` on success — the side effect is the file, so assertions must
re-read the destination, per `GUIDELINES.md` Step 6 "side effects the action does
not return").

**Production refactor: not needed.** `ModelDir` is already a public field and
`GENERAL.md` Change A (env-overridable `MODEL_DIR`) is already implemented, so
the test can point the action at a `t.TempDir()` without touching source.

**Tier / tag split:**

| Tag | Tests | Env |
|---|---|---|
| `fixture` | all tests in this plan (they read real RAS files from `testData/`) | `RAS_RUNNER_TEST_DATA` (default `./testData`); HDF5 C library for the geo HDF5 read |

Every test calls a skip helper at the top (`testutil.SkipIfNoTestData(t)` per
`GENERAL.md` Change B, or the local `requireFixture` helper) so a missing
`testData/` produces a **skip**, not a failure — required for the CI `fixture`
job to stay green when data is absent.

## 3. Fixtures (concrete)

All under `testData/` (resolved via `testutil.TestDataDir()`), **already in
place**:

| Fixture | Path | What it provides | Verified properties |
|---|---|---|---|
| b-file (primary) | `testData/multiDamBreach.b01` | a `Breach Data` block with **2** structures (SNetID `3` and `6`) | line 79 `Breach Data`, line 80 count `2`; LF line endings; structure 3 = row 81 (cells: `3`, `5700`, …), structure 6 = row 90; failure-elevation row for each structure is its **2nd** row (no mass-wasting row — col index 13 is `0`) |
| geometry HDF5 (self-contained) | `actions/link/testdata/update-breach-data/src.hdf` | the `geoHdfFile` input (the payload names it `lewisville.p01.tmp.hdf`; this is the small checked-in extract used by self-contained/`unit`-tier runs) | **17 KB**, extracted from `testData/lewisville.p01.tmp.hdf`. Contains only the root `File Version` attribute (`"HEC-RAS 6.4.1 June 2023"` → non-6.6 path) and the compound dataset `Geometry/Structures/Attributes/` (`{2/Inf}`, pre-6.6 `structuresAttr` layout). Verified via `ras.ReadSNetIDToNameFromGeoHDF` → `{"nid_tx00008": 2, "nid_tx00008_2": 3}`. **Non-tautology:** `failure_elevations.json` contains `location: "nid_tx00008"` (`failure_elevation: 463.52283361141053`), which maps to SNetID 2 — the structure in `lewisville.b01`'s breach block — so a payload-driven run against this geo file actually amends the b-file. Regenerate: `h5copy -p -i testData/lewisville.p01.tmp.hdf -o src.hdf -s "/Geometry/Structures/Attributes/" -d "/Geometry/Structures/Attributes/"` then set the root `File Version` attribute to `"HEC-RAS 6.4.1 June 2023"`. |
| b-file (alt) | `testData/DamBreachOverlapDem.b01` | a `Breach Data` block with **1** structure (SNetID `2`) | used for the single-breach path; LF line endings |
| geometry HDF5 | `testData/Duwamish_17110013.g01.hdf` | `Geometry/Structures/Attributes/` compound dataset → `SNETidToStructName` map | **must be generated by HEC RAS** (`GENERAL.md` §5). The map is keyed by the `Connection` field — so the `location` values in the fragility JSON must match the `Connection` strings present in *this* geo file for the amendment to take effect |
| fragility JSON (primary) | `testData/failure_elevations.json` | `{"results":[{"location":"nid_tx00001","failure_elevation":463.52283361141053}, ...]}` (many entries) | real fragility output; **only the entries whose `location` is a key in the geo file's SNET map actually amend** the b-file |
| fragility JSON (tiny) | `testData/testFragilityCurveOutput.json` | `{"results":[{"location":"2","failure_elevation":100.87824735121977}]}` | single entry, `location` = `"2"` — matches SNetID-2 structures when the map contains key `"2"` (true for `DamBreachOverlapDem.b01`-style geos) |

**Non-tautology note.** The primary test must prove *mutation*, not be vacuously
true. `multiDamBreach.b01`'s breach block currently reads, for the two
structures:

```
       3    5700      .5       T       F ... 2.6       0       T       T               0
     200     595              .5      .5       T       T       1        <- SNetID 3 failure-elev row, cell0 = "     200"
...
       6    3200      .5       T       F ... 2.6       0       T       T               0
     200     565              .5      .5       T       T       1        <- SNetID 6 failure-elev row, cell0 = "     200"
```

After a successful amendment of a location that maps to SNetID 3, cell 0 of the
SNetID-3 failure-elevation row becomes the 8-char formatting of the
`failure_elevation` from the fragility JSON (e.g. `100.8782` for the tiny
fixture), which is **visibly different** from the original `     200`. The test
asserts (a) that cell changed to the expected value, and (b) that **at least one
other cell/structure is byte-for-byte unchanged** — so the assertion cannot pass
if `Write()` simply re-emits the original or if the amendment hits the wrong row.
The implementer must read the actual pre-amendment cell value at test time
(re-`InitBFile` the staged copy before `Run()`) rather than hardcode `200`,
because the exact original cell depends on which structure the geo file maps the
chosen `location` to.

**Payload provenance.** `testData/actions/link/update-breach-data/payload`
**already exists** and is the reference `cc.Payload` for this action:

```json
{
    "actions": [
        {
            "name": "update-breach-bfile",
            "description": "updating failure elevation triggers",
            "type": "link",
            "attributes": {
                "bFile": "lewisville.b01",
                "fcFile": "failure_elevations.json",
                "geoHdfFile": "lewisville.p01.tmp.hdf"
            }
        }
    ]
}
```

The test does **not** use this payload for the primary path (it names
`lewisville.b01`/`lewisville.p01.tmp.hdf`, which do not carry the breach
structures this test asserts on). It is used only for the **adapter/wiring
test**, which loads it, **edits the attributes in-memory** to point at the staged
fixtures, and confirms `Run()` accepts the payload shape. Required in-memory
edits for the wiring test (no file copy — mutate the decoded struct):

- `payload.Actions[0].Attributes["bFile"]` → the staged b-file name
  (`"multiDamBreach.b01"`).
- `payload.Actions[0].Attributes["fcFile"]` → the staged fragility JSON name
  (`"failure_elevations.json"`).
- `payload.Actions[0].Attributes["geoHdfFile"]` → the staged geo HDF5 name
  (`"Duwamish_17110013.g01.hdf"`).

**Do not rename or "normalize" the attribute keys** (`bFile`/`fcFile`/
`geoHdfFile`) — they are the exact literals `Run()` reads (contrast with
`column-to-bc`'s `src`/`dest` and `refline-to-bc`'s `refline` — different
templates per action, per `GENERAL.md` §8).

## 4. Setup

- **Resolve fixtures** via `testutil.TestDataDir()` (Change B):
  `td := testutil.TestDataDir()` then `filepath.Join(td, "multiDamBreach.b01")`,
  etc. Call `testutil.SkipIfNoTestData(t)` first.
- **Stage into a temp model dir:** `modelDir := t.TempDir()`; `copyFile(t, ...)`
  (the existing helper in `actions/link/helpers_test.go`) each of the three
  fixtures into `modelDir` under their bare names. **Copy, never point the
  action at `testData/` directly** — `Run()` rewrites the b-file in place, so
  staging protects the checked-in fixture.
- **Build the runner directly** (no `PluginManager` needed — see Step 5 above):

  ```go
  runner := &UpdateBfileAction{
      ActionRunnerBase: cc.ActionRunnerBase{
          ActionName: "update-breach-bfile",
          Action: cc.Action{
              Type: "update-breach-bfile",   // the registered name
              Description: "update bfile breach elevations",
              IOManager: cc.IOManager{
                  Attributes: cc.PayloadAttributes{
                      "bFile":      "multiDamBreach.b01",
                      "geoHdfFile": "Duwamish_17110013.g01.hdf",
                      "fcFile":     "failure_elevations.json",
                  },
              },
          },
      },
      ModelDir: modelDir,   // set the field directly — no MODEL_DIR env needed
  }
  ```

- **No `t.Setenv("MODEL_DIR", ...)`** is required because `ModelDir` is set
  explicitly on the struct (it only falls back to `actions.MODEL_DIR` when the
  field is empty). Setting the env var is an acceptable alternative if a subtest
  deliberately leaves `ModelDir` empty to exercise the fallback.
- **Wrinkles (Step 6):**
  - **In-place side effect.** `Run()` returns `nil` on success; the only
    observable output is the rewritten b-file. Every positive assertion must
    **re-read `modelDir/<bFile>`** after `Run()`.
  - **Silent skip on amendment failure.** A fragility entry whose `location` is
    not a key in `SNETidToStructName` is logged, not returned. Do not assert an
    error for it.
  - **`GetStringOrFail("bFile")` panics** (cc-go-sdk `GetOrFail` calls
    `log.Fatalf`) if the `bFile` attribute is *absent*. The missing-`bFile`
    path is therefore **not testable via a returned error** — do not write a
    subtest for it. The missing-`geoHdfFile`/`fcFile` paths *are* testable
    (they use `GetString`, which returns an error).
  - **HDF5 C library** is required to open `Duwamish_17110013.g01.hdf`
    (rides on the `hdf5-base` CI image; locally via `Dockerfile.dev`).
  - **Line endings:** `multiDamBreach.b01` is LF; `lewisville.b01` is CRLF. The
    primary test uses the LF file so `strings.Contains`/cell assertions are not
    affected by `\r`.

## 5. Test cases

All in `actions/link/update-breach-data_test.go`, `//go:build fixture`,
`package actions`. Names below are the required set.

**Primary (happy path, non-tautological):**

- `TestUpdateBfileAction_Run_AmendsBreachElevation`
  - Stage `multiDamBreach.b01` + `Duwamish_17110013.g01.hdf` +
    `failure_elevations.json` into `modelDir`.
  - **Before:** `InitBFile` the staged b-file; snapshot the breach block's
    failure-elevation cells (record the original cell strings for every
    `*BreachData`).
  - Build `runner` as above; call `Run()`.
  - Assert `Run()` returns `nil`.
  - **After:** re-`InitBFile` the staged b-file; for each fragility entry whose
    `location` is in the geo file's SNET map, assert that structure's
    failure-elevation cell 0 now parses (within `1e-3` relative) to the
    entry's `failure_elevation`, **and** that it differs from the pre-amendment
    snapshot for at least one such structure (mutation proof). Assert the
    cell count and all *other* cells of the breach block are unchanged.
  - Note: the exact set of amended structures depends on the geo file's
    `Connection` values; the implementer reads them at test time via
    `bf.SNETidToStructName` rather than hardcoding. If the chosen fragility
    file shares no `location` with the geo file, the test must `t.Fatalf`
    (it would be vacuous) — see the guard in the skeleton.

**Single-breach path:**

- `TestUpdateBfileAction_Run_SingleBreach`
  - Stage `DamBreachOverlapDem.b01` (1 structure, SNetID 2) + a geo HDF5 whose
    SNET map contains a `location` → SNetID `2` (use
    `testFragilityCurveOutput.json`, `location: "2"`, `failure_elevation:
    100.87824735121977`, with the corresponding geo file; if no geo file in
    `testData/` maps `"2"`, skip with a clear message — flag as a data gap, see
    Verification matrix).
  - Assert the single breach's failure-elevation cell becomes
    `100.8782` (8-char format) and `Run()` returns `nil`.

**Silent-skip behavior:**

- `TestUpdateBfileAction_Run_SkipsUnknownLocations`
  - Write a **synthetic** fragility JSON (in `modelDir`, not `testData/`) with
    one entry whose `location` is a string that is *not* any key in the geo
    file's SNET map (e.g. `"__no_such_structure__"`).
  - Assert `Run()` returns `nil` (the failure is logged, not returned) and the
    b-file is **byte-for-byte identical** to the staged original (no amendment
    applied). This pins the silent-skip contract.

**Error paths (exact strings, Step 4):**

- `TestUpdateBfileAction_Run_MissingBFile`
  - Attributes point `bFile` at a name not staged in `modelDir`.
  - Assert error contains `was not found in local directory. Run copy-local first`.
- `TestUpdateBfileAction_Run_MissingGeoHDFAttribute`
  - Omit the `geoHdfFile` attribute.
  - Assert error contains `action attributes do not include a geoHdfFile`.
- `TestUpdateBfileAction_Run_GeoHDFNotReadable`
  - Stage a `geoHdfFile` that exists but is not a valid HDF5 (e.g. copy a
    `.b01` text file under the `.hdf` name).
  - Assert error contains `unable to set the snetID from the geohdf:`.
- `TestUpdateBfileAction_Run_MissingFcFileAttribute`
  - Omit the `fcFile` attribute.
  - Assert error contains `action attributes do not include a fcFile`.
- `TestUpdateBfileAction_Run_FcFileNotFound`
  - `fcFile` attribute names a file not staged.
  - Assert error contains `unable to read the fcFile:`.
- `TestUpdateBfileAction_Run_FcFileBadJSON`
  - Stage `fcFile` with content `{"results": ["not-an-object"]}` (wrong shape)
    or plain `not json`.
  - Assert error contains `error unmarshaling fragility curve from`.

**Adapter/wiring (payload-driven, thin):**

- `TestUpdateBfileAction_Run_FromPayload`
  - `json.Unmarshal` `testData/actions/link/update-breach-data/payload` into
    `cc.Payload`; apply the three in-memory attribute edits from §3; build the
    runner from `pm.Actions[0]` (construct `pm := &cc.PluginManager{Payload:
    payload}` and set `ModelDir` on the runner). Call `Run()`.
  - Assert `Run()` returns `nil` and the staged b-file was modified (bytes
    changed). **Do not re-assert the amended values** — that is the primary
    test's job.

## 6. Synthetic data

- **Bad-JSON `fcFile`:** written at test time with `os.WriteFile` into
  `modelDir` (no HDF5 needed): `{"results": ["bad"]}` or `this is not json`.
  Drives E7.
- **Invalid geo HDF5:** copy `testData/multiDamBreach.b01` (a text file) to
  `modelDir/Duwamish_17110013.g01.hdf` so the path exists but `util.OpenFile`
  fails. Drives E4. No `go-hdf5` write API needed.
- **Unknown-location fragility JSON:** `os.WriteFile` into `modelDir`:
  `{"results":[{"location":"__no_such_structure__","failure_elevation":123.45}]}`.
  Drives the silent-skip test.
- No synthetic HDF5 is required anywhere in this plan — the only HDF5 read is
  the real `Duwamish_17110013.g01.hdf`.

## 7. Verification matrix

| Concern | Caught by |
|---|---|
| Correct structure's failure elevation amended (not the wrong row) | `TestUpdateBfileAction_Run_AmendsBreachElevation` (cell0 of mapped structure changes; others unchanged) |
| Amendment value equals the fragility `failure_elevation` | `TestUpdateBreach…AmendsBreachElevation` (parse amended cell ≈ `failure_elevation`, `1e-3` rel) + `TestUpdateBfileAction_Run_SingleBreach` (== `100.8782`) |
| Mutation is real (non-tautology) | `TestUpdateBreach…AmendsBreachElevation` (amended cell differs from pre-snapshot; guard fatals if no location matches the geo map) |
| Single-breach file handled | `TestUpdateBfileAction_Run_SingleBreach` |
| Unknown `location` is silently skipped, file unchanged | `TestUpdateBreach…SkipsUnknownLocations` |
| `bFile` missing → copy-local error | `TestUpdateBreach…MissingBFile` |
| `geoHdfFile` attribute missing | `TestUpdateBreach…MissingGeoHDFAttribute` |
| geo HDF5 unreadable → wrapped error | `TestUpdateBreach…GeoHDFNotReadable` |
| `fcFile` attribute missing | `TestUpdateBreach…MissingFcFileAttribute` |
| `fcFile` not found | `TestUpdateBreach…FcFileNotFound` |
| `fcFile` bad JSON → unmarshal error | `TestUpdateBreach…FcFileBadJSON` |
| Payload-driven wiring (attributes from a `cc.Payload`) | `TestUpdateBreach…FromPayload` |
| `ModelDir` field resolution (not `MODEL_DIR` env) | every test (field set to `t.TempDir()`; files found) |
| In-place rewrite side effect observed | every positive test re-reads the staged file after `Run()` |
| **Gap:** missing `bFile` attribute panics (`GetStringOrFail` → `log.Fatalf`), not a returned error | **not covered** — flagged; not testable as an error path |
| **Gap:** `TestUpdateBreach…SingleBreach` needs a geo file mapping `"2"` | **flagged** — if no `testData/` geo file has `Connection == "2"`, the test skips with a clear message; acquiring such a geo file is a data task, not a code task |

## 8. cc-go-sdk construction note

`UpdateBfileAction.Run()` uses **no** `cc.PluginManager` API — only
`Action.Attributes` (a `cc.PayloadAttributes` = `map[string]any`) and the
`ModelDir` field. Therefore:

- The `GENERAL.md` Section 4 recipe (load payload → `cc.ConnectStores` →
  `SetParent`) is **not required** for this action. There are no stores to
  connect and no data sources to resolve.
- The `FromPayload` wiring test still loads a real `cc.Payload` from disk to
  exercise the attribute-parsing path faithfully, but it **skips**
  `ConnectStores` (the payload carries none) and simply reads
  `pm.Actions[0].Attributes`.
- **No `cc-go-sdk` dependency or `go.mod` change is needed** for this test — the
  existing `cc.Action`, `cc.IOManager`, `cc.ActionRunnerBase`, and
  `cc.PayloadAttributes` types are all already exported in the pinned SDK
  (verified in `cc-go-sdk` `payload.go` / `pluginmanager.go` at the version
  behind the current `replace` directive in `go.mod`).

## 9. Appendix — self-contained implementation notes

*Functions under test (from `actions/link/update-breach-data.go`):*
- `UpdateBfileAction.Run() error` — **the only symbol under test.** It is an
  adapter; needs a `cc.Action` with `Attributes` (`cc.PayloadAttributes`) and a
  `ModelDir` string. No `PluginManager` required.
- `UpdateBfileAction` struct fields: `cc.ActionRunnerBase` (embedded) and
  `ModelDir string`.
- Registered name: `"update-breach-bfile"` (use this for `Action.Type` and
  `ActionRunnerBase.ActionName`).

*Delegated functions (already covered by `ras`/`fragilitycurve` tests — do not
re-assert their internals):*
- `ras.InitBFile(bfilePath string) (*ras.Bfile, error)`
- `(*ras.Bfile).SetSNetIDToNameFromGeoHDF(filePath string) error` — builds
  `Bfile.SNETidToStructName map[string]int`.
- `(*ras.Bfile).AmmendBreachElevations(structureName string, newFailureElevation float64) error`
  — errors (does **not** amend) if `SNETidToStructName` is nil or the name is not
  a key; returns `"structure name, %v, did not exist in bFile"` for an unknown
  name (the action swallows this and logs).
- `ras.Bfile.Write() ([]byte, error)`
- `fragilitycurve.ModelResult` — `Results []FragilityCurveLocationResult`,
  fields `Name` (`json:"location"`), `FailureElevation`
  (`json:"failure_elevation"`).

*`cc-go-sdk` surface used (verified, pinned via the `replace` in `go.mod`):*
- `cc.ActionRunnerBase{ActionName string; Action cc.Action; PluginManager
  *cc.PluginManager; ContinueOnError bool}` — embed in `UpdateBfileAction`.
- `cc.Action{IOManager; Type, Description, Name string}` — set `Type` to the
  registered name and `IOManager.Attributes` to the `cc.PayloadAttributes`.
- `cc.IOManager{Attributes cc.PayloadAttributes; Stores []DataStore; Inputs
  []DataSource; Outputs []DataSource}` — only `Attributes` is used here.
- `cc.PayloadAttributes map[string]any` — literal `cc.PayloadAttributes{
  "bFile": "...", "geoHdfFile": "...", "fcFile": "..." }`.
- `cc.Payload{IOManager; Actions []Action}` — for the `FromPayload` test;
  decode with `json.Unmarshal`.
- **Not used by this action:** `GetStore`, `GetInputDataSource`,
  `GetOutputDataSource`, `GetReader`, `Get`, `Put`, `Copy`, `ConnectStores`.

*`ras` types the test reads after re-`InitBFile` (to assert the amendment):*
- `(*ras.Bfile).BfileBlocks []ras.BfileBlock` — iterate; type-assert
  `bd, ok := block.(*ras.BreachData)`.
- `ras.BreachData` exported fields: `SNetID int`, `NumRows int`,
  `FailureElevationRowNum int`, `BreachDataRows [][]string` (each row is a
  slice of 8-char cells). The amended cell is
  `BreachDataRows[FailureElevationRowNum][0]`; parse it with
  `strconv.ParseFloat(cell, 64)`.

*Staging helper (already in `actions/link/helpers_test.go`, reuse as-is):*
```go
func copyFile(t *testing.T, src, dest string)
func requireFixture(t *testing.T, dir, name string) string
```

*Test-data resolution (Change B):* use
`testutil.TestDataDir()` / `testutil.SkipIfNoTestData(t)` (package
`internal/testutil`, per `GENERAL.md` Change B). If that package is not yet
created, fall back to a local `helpers_test.go` duplicate of the 6-line helper
in the same package.

*Build tags & file header:* single file
`actions/link/update-breach-data_test.go`, `//go:build fixture`,
`package actions`. All tests call `testutil.SkipIfNoTestData(t)` (or
`requireFixture`) first.

*Minimal skeleton (shape, not full implementation):*
```go
//go:build fixture
package actions

import (
    "encoding/json"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "testing"

    "ras-runner/internal/testutil"
    "ras-runner/ras"

    cc "github.com/usace-cloud-compute/cc-go-sdk"
)

const ubdPayloadPath = "actions/link/update-breach-data" // relative to RAS_RUNNER_TEST_DATA

func newUBDRunner(t *testing.T, modelDir string, attrs cc.PayloadAttributes) *UpdateBfileAction {
    t.Helper()
    return &UpdateBfileAction{
        ActionRunnerBase: cc.ActionRunnerBase{
            ActionName: "update-breach-bfile",
            Action: cc.Action{
                Type:        "update-breach-bfile",
                Description: "update bfile breach elevations",
                IOManager:   cc.IOManager{Attributes: attrs},
            },
        },
        ModelDir: modelDir,
    }
}

func stageUBDFixtures(t *testing.T, bfile, geoHdf, fcFile string) (modelDir string) {
    t.Helper()
    testutil.SkipIfNoTestData(t)
    td := testutil.TestDataDir()
    modelDir = t.TempDir()
    for _, name := range []string{bfile, geoHdf, fcFile} {
        copyFile(t, filepath.Join(td, name), filepath.Join(modelDir, name))
    }
    return modelDir
}

func TestUpdateBfileAction_Run_AmendsBreachElevation(t *testing.T) {
    bfile, geoHdf, fcFile := "multiDamBreach.b01", "Duwamish_17110013.g01.hdf", "failure_elevations.json"
    modelDir := stageUBDFixtures(t, bfile, geoHdf, fcFile)

    // snapshot original failure-elevation cells
    before, err := ras.InitBFile(filepath.Join(modelDir, bfile))
    if err != nil { t.Fatalf("InitBFile(before): %v", err) }
    orig := map[int][]string{} // SNetID -> failure-elevation row cells
    for _, blk := range before.BfileBlocks {
        if bd, ok := blk.(*ras.BreachData); ok {
            orig[bd.SNetID] = append([]string(nil), bd.BreachDataRows[bd.FailureElevationRowNum]...)
        }
    }

    runner := newUBDRunner(t, modelDir, cc.PayloadAttributes{
        "bFile": bfile, "geoHdfFile": geoHdf, "fcFile": fcFile,
    })
    if err := runner.Run(); err != nil { t.Fatalf("Run: %v", err) }

    // re-read and assert amendment
    after, err := ras.InitBFile(filepath.Join(modelDir, bfile))
    if err != nil { t.Fatalf("InitBFile(after): %v", err) }
    // load the fragility JSON to know the expected failure_elevation per location
    var fc struct{ Results []struct{
        Location string  `json:"location"`
        Elev     float64 `json:"failure_elevation"`
    } } `json:"results"`
    // (decode from modelDir/fcFile) ...
    amended := 0
    for _, blk := range after.BfileBlocks {
        bd, ok := blk.(*ras.BreachData)
        if !ok { continue }
        cell := bd.BreachDataRows[bd.FailureElevationRowNum][0]
        v, err := strconv.ParseFloat(cell, 64)
        if err != nil { t.Fatalf("amended cell %q not a float: %v", cell, err) }
        // find matching fragility entry via after.SNETidToStructName inverse
        // assert |v - expected| <= 1e-3*|expected| and v != orig cell for >=1 structure
        if strings.TrimSpace(cell) != strings.TrimSpace(orig[bd.SNetID][0]) { amended++ }
    }
    if amended == 0 { t.Fatalf("no breach elevation changed — test is vacuous (check geo SNET map vs fragility locations)") }
}

func TestUpdateBfileAction_Run_SkipsUnknownLocations(t *testing.T) {
    // stage real bfile + real geo hdf, but a synthetic fcFile with an unknown location
    // assert Run()==nil and staged bfile bytes == original bytes
}

func TestUpdateBfileAction_Run_MissingBFile(t *testing.T) {
    // attrs bFile -> "does-not-exist.b01"; assert err contains "was not found in local directory. Run copy-local first"
}
// ... MissingGeoHDFAttribute, GeoHDFNotReadable, MissingFcFileAttribute,
// ... FcFileNotFound, FcFileBadJSON, SingleBreach, FromPayload ...
```

*What the implementer does **NOT** need to read:* the rest of `actions/`,
`ras/`, `fragilitycurve/`, other test files (except to reuse
`copyFile`/`requireFixture` from `actions/link/helpers_test.go`), or the
cc-go-sdk internals (the surface above is complete). The only production file to
read is `actions/link/update-breach-data.go`. The delegated `ras`/`fragilitycurve`
behavior is pinned by the error strings and the `BreachData` field list above.
