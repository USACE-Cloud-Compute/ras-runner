# Test plan — `actions/link/update-bfile-skip-dss_test.go`

> **Read `docs/plans/test/GENERAL.md` first.** It holds the shared context this
> plan assumes: the testing tiers, the `MODEL_DIR` override in Section 2 Change
> A, the skip helpers, the `testdata/` convention, and the CI/env setup. This
> file is self-contained for everything *specific* to the update-bfile-skip-dss
> test.

- **Test file:** `actions/link/update-bfile-skip-dss_test.go` — **new**
- **Package:** `package actions` (same package as the action, matching the
  sibling tests in `actions/link/`).
- **Production file under test:** `actions/link/update-bfile-skip-dss.go` (the
  *only* production file the implementer needs to read, in addition to this plan
  + `GENERAL.md`).
- **Fixture:** `actions/link/testdata/update-bfile-skip-dss/src.b01` —
  **already in place** (2.9 KB). It is a real RAS **b-file** (plain text, not
  HDF5 — hence the `.b01` name), treated as opaque text by the test. No
  content changes and no source code is modified.

---

## Testing strategy — split by what is actually under test

This is a deliberately small action; the test stays small.

`Run()` **is** the logic: it does attribute parsing, path construction, an
existence check, a contains-check, an append, and a file write. There is no
helper it delegates to — no separate pure-logic function exists.

**Adapter concern: none.** `Run()` calls exactly **one** cc-go-sdk API:
`uba.Action.Attributes.GetStringOrFail("bFile")`, which is a pure map lookup
over the action's own `PayloadAttributes` (cc-go-sdk `payload-attributes.go`)
— it is **not** a `cc.PluginManager` method and needs no `PluginManager`, no
store, no session, and no `CC_*` env. Everything else is `os`/`fmt`/`strings`
on a local file. So the test builds the runner struct directly (the same shape
the sibling `update-breach-data_test.go` uses) and needs no `cc.ConnectStores`,
no payload fixture, no store.

**Tier:** `unit` — pure string/file manipulation on a b-file; no HDF5 C
library, no RAS files, no env. Runs in CI with zero external data.

**No production refactor is needed** — the logic is `Run()` itself and is
directly callable with a staged temp file.

## How the action works (verified from source)

- **Registration:** `cc.ActionRegistry.RegisterAction("update-bfile-skip-dss",
  &UpdateBfileSkipDSSAction{})`.
- **Struct:** `UpdateBfileSkipDSSAction` embeds `cc.ActionRunnerBase` and has
  one extra field, `ModelDir string`.
- **Constant:** `SKIPDSS = "Extra Commands\n1\nSKIP_HDF_DSS"` (package-level,
  in the same package as the test — the assertion may reference `SKIPDSS`
  directly instead of re-typing the literal).
- **Control flow of `Run()`:**
  1. If `uba.ModelDir == ""` → set it to `actions.MODEL_DIR`.
  2. `bFileName := uba.Action.Attributes.GetStringOrFail("bFile")` — **required**
     string attribute (the only attribute the action reads).
  3. `bfilePath = fmt.Sprintf("%v/%v", uba.ModelDir, bFileName)` — the file
     name is resolved **relative to `ModelDir`** (this is a raw string
     concatenation; the attribute holds a bare file name, not a path).
  4. If `!actions.FileExists(bfilePath)` → return error
     `fmt.Errorf("input source %s, was not found in local directory. Run copy-local first", bfilePath)`
     (note: `%s`, so the message embeds the **full** `bfilePath`).
  5. Read the whole file; if `!strings.Contains(rawString, SKIPDSS)` → append
     `fmt.Sprintf("%v\n%v", rawString, SKIPDSS)`, i.e. the existing content,
     one newline, then the `SKIPDSS` block.
  6. Write the result back to the **same path** with mode `0600` (in-place
     mutation — the assertion must re-read the file to verify).

- **Attribute inventory:**

  | name | type | required/optional | semantics |
  |---|---|---|---|
  | `bFile` | string | required (`GetStringOrFail`) | bare b-file name, resolved against `ModelDir` |

  The `ModelDir` field is a struct field, not an attribute; the action doc
  mentions a `ModelDir` attribute, but the source only reads `bFile`. Tests set
  the field directly.

- **Branches / error paths:**
  | branch | trigger | exact error text | covered by |
  |---|---|---|---|
  | file missing | `ModelDir/bFile` does not exist | `input source <ModelDir>/missing.b01, was not found in local directory. Run copy-local first` (assert with `strings.Contains(err, "was not found in local directory")` and `strings.Contains(err, "copy-local")`) | `TestUpdateBfileSkipDSS_MissingBFile` |
  | block absent | file has no `SKIPDSS` substring | — (nil error; block appended) | `TestUpdateBfileSkipDSS_AppendsBlock` |
  | block present | file already contains `SKIPDSS` | — (nil error; file unchanged) | `TestUpdateBfileSkipDSS_Idempotent` |

## Tier / tag split

- `unit` — all three tests. No HDF5, no `RAS_RUNNER_TEST_DATA`, no `CC_*` env,
  no `PluginManager`. Runs on every push/PR via `go test -tags unit ./...`.

## Fixtures

- **`actions/link/testdata/update-bfile-skip-dss/src.b01`** (2933 bytes) — a
  real HEC-RAS b-file (`DamBreachOverlapDem`, HEC-RAS 6.5) with block headers
  (`Initial Conditions Flow Information`, `Job Control Information`,
  `Breach Data`, …).
  - **Provenance:** real RAS output, already checked in under this `testdata/`
    dir.
  - **Key property (non-tautology precondition):** it does **not** contain
    `Extra Commands` or `SKIP_HDF_DSS` anywhere (verified: zero occurrences).
    Therefore the append branch is exercised for real: the post-condition
    "file ends with the `SKIPDSS` block" is only true if `Run()` actually
    mutated the file — a no-op `Run()` would leave the fixture pristine and
    the assertion fails.
  - The test does **not** parse the b-file at all (it is treated as opaque
    text); its content only needs to be a plausible b-file without the
    `SKIPDSS` block.
- **Idempotency input:** the same fixture with the `SKIPDSS` block
  pre-appended (built at test time by staging `src.b01` + `"\n" + SKIPDSS`
  into the temp dir — no extra fixture file needed).
- **Missing-file case:** no fixture; just point the attribute at a name that
  was never staged.

No `cc.Payload` fixture is needed (see "cc-go-sdk construction" below).

## Setup

- `modelDir := t.TempDir()`; stage the fixture into it as
  `src.b01` (use the existing `copyFile` helper in
  `actions/link/helpers_test.go` — same package, no import needed).
- **`MODEL_DIR` wrinkle (Step 6):** `MODEL_DIR` is a package-level `var`
  initialized once at import (GENERAL.md Change A is already implemented), so
  `t.Setenv("MODEL_DIR", …)` does **not** affect it. In every test, set the
  action's **`ModelDir` field directly** (the primary way) and, for the
  fallback test, reassign the variable with a save/restore `t.Cleanup` (the
  same `setModelDir` pattern used by `column-to-bc_test.go` /
  `refline-to-bc_test.go`):

  ```go
  func setModelDir(t *testing.T, dir string) {
      t.Helper()
      orig := actions.MODEL_DIR
      actions.MODEL_DIR = dir
      t.Cleanup(func() { actions.MODEL_DIR = orig })
  }
  ```

  The append and idempotency tests set only the field and must **not** depend
  on `MODEL_DIR`; the fallback test sets the field to `""` *and* swaps
  `actions.MODEL_DIR`, so it pins the fallback branch specifically.
- Build the runner exactly as `update-breach-data_test.go` does (verified
  shapes, see Appendix):

  ```go
  action := cc.Action{
      Type:        "update-bfile-skip-dss",
      Description: "update bfile",
      IOManager: cc.IOManager{
          Attributes: cc.PayloadAttributes{"bFile": "src.b01"},
      },
  }
  runner := UpdateBfileSkipDSSAction{
      ActionRunnerBase: cc.ActionRunnerBase{
          ActionName: "update-bfile-skip-dss",
          Action:     action,
      },
      ModelDir: modelDir,
  }
  ```

- **Do not** call `t.Setenv` on `MODEL_DIR` for the field-driven tests, and do
  **not** build a `cc.PluginManager` at all.

## Test cases

All three are `unit`-tagged, in `package actions`.

### `TestUpdateBfileSkipDSS_AppendsBlock` — **primary coverage**

- **Inputs:** staged `modelDir/src.b01` (pristine fixture — no `SKIPDSS`
  block); attribute `bFile: "src.b01"`; `ModelDir: modelDir`.
- **Call:** `runner.Run()`; expect `nil` error.
- **Assertions (re-read `modelDir/src.b01` after `Run`):**
  - `got == orig + "\n" + SKIPDSS`, where `orig` is the byte content read
    before the call — pins the exact append form (one separating newline, no
    trailing additions).
  - `strings.Count(got, SKIPDSS) == 1` (appended exactly once).
  - `got` ends with `SKIPDSS` (`strings.HasSuffix`).

### `TestUpdateBfileSkipDSS_Idempotent`

- **Inputs:** staged `modelDir/src.b01` pre-seeded with
  `orig + "\n" + SKIPDSS` (build this at test time: `copyFile` then append, or
  write the concatenated bytes); same attribute and field setup as above.
- **Call:** `runner.Run()`; expect `nil` error.
- **Assertions:** re-read the file — content is **byte-identical to the seeded
  content** (not appended twice), and `strings.Count(got, SKIPDSS) == 1`.

### `TestUpdateBfileSkipDSS_MissingBFile`

- **Inputs:** empty `modelDir` (nothing staged); attribute
  `bFile: "missing.b01"`; `ModelDir: modelDir`.
- **Call:** `runner.Run()`.
- **Assertions:** error is non-nil and
  `strings.Contains(err.Error(), "was not found in local directory")` and
  `strings.Contains(err.Error(), "copy-local")`; additionally
  `strings.Contains(err.Error(), filepath.Join(modelDir, "missing.b01"))`
  (the full path is embedded via `%s`). Also assert the temp dir is still
  empty (the action must not create the file).

### `TestUpdateBfileSkipDSS_ModelDirFallback` — pins the `MODEL_DIR` branch

- **Inputs:** staged `modelDir/src.b01` (pristine); attribute
  `bFile: "src.b01"`; **`ModelDir` field left as `""`**; `setModelDir(t,
  modelDir)`.
- **Call:** `runner.Run()`; expect `nil` error.
- **Assertions:** `got == orig + "\n" + SKIPDSS` (same as the primary test) —
  proves the `""` field falls back to `actions.MODEL_DIR`.

## Synthetic data

None. The append and idempotency inputs are both derived at test time from the
single `src.hdf` fixture (copy, or copy + append the `SKIPDSS` block). The
missing-file path needs no file at all.

## Verification matrix

| Concern | Caught by |
|---|---|
| `SKIPDSS` block appended with the exact form (`orig + "\n" + SKIPDSS`) when absent | `TestUpdateBfileSkipDSS_AppendsBlock` (full-byte equality) |
| Appended exactly once, at the end | `TestUpdateBfileSkipDSS_AppendsBlock` (count == 1, `HasSuffix`) |
| Idempotency — already-present block is **not** re-appended | `TestUpdateBfileSkipDSS_Idempotent` (byte-identical, count == 1) |
| Missing b-file → exact error text incl. full path + "Run copy-local first" | `TestUpdateBfileSkipDSS_MissingBFile` |
| `bFile` attribute parsed from action attributes and resolved relative to `ModelDir` | all tests (path is `ModelDir/src.hdf`) |
| `ModelDir == ""` falls back to `actions.MODEL_DIR` | `TestUpdateBfileSkipDSS_ModelDirFallback` |
| In-place mutation (file content rewritten) | `TestUpdateBfileSkipDSS_AppendsBlock` (re-read after `Run`) |
| Non-tautology: a no-op `Run()` would fail the append assertion | `TestUpdateBfileSkipDSS_AppendsBlock` (fixture provably lacks the block) |

No gaps: every branch of `Run()` (fallback, missing-file, absent-block,
present-block) has a named test.

## cc-go-sdk construction note

The action's **only** cc-go-sdk surface is
`Action.Attributes.GetStringOrFail("bFile")` — a method on the action's
embedded `IOManager.Attributes` (`cc.PayloadAttributes`, a `map[string]any`).
It is a pure in-memory map lookup: **no `cc.PluginManager`, no store, no
`Session`, no `cc.ConnectStores`, no payload fixture, no `CC_*` env.** The
recipe in `GENERAL.md` Section 4 does not apply here — it is overkill — and
the `cc-go-sdk` `replace` directive in `go.mod` is irrelevant to this test.

**Wrinkle (verified):** `GetOrFail` calls `log.Fatalf` (not `t.Fatal`) when an
attribute is missing or mistyped — a missing `bFile` would **abort the whole
test process**, not return a recoverable error. Do **not** add a
"missing attribute" test case; the one attribute this action reads is always
supplied by the tests above. (Flagged as a known sharp edge in the SDK; a
hardening task, out of scope here.)

**Wrinkle 2 — `0600` is not observable on an existing file (verified during
implementation):** `os.WriteFile(path, bytes, 0600)` passes the mode only to
the *creation* syscall; when the file already exists the kernel ignores the
mode argument and the pre-existing mode is preserved. Since the test stages
the fixture with `copyFile` (mode `0644`), asserting the file ends up `0600`
**fails**. Do not assert the file mode; the content assertions are the real
coverage.

**Wrinkle 3 — reuse the existing `setModelDir` helper:** `setModelDir` is
already defined in `actions/link/refline-to-bc_test.go` (same package,
`package actions`). Reuse it; defining a second copy in this test file causes
a redeclaration compile error.

**Wrinkle 4 — `Run` has a pointer receiver:** build the runner as a pointer
(`newSkipDSSRunner` returns `*UpdateBfileSkipDSSAction`); calling
`Run()` on a non-addressable value fails to compile.

## Appendix — self-contained implementation notes

Everything below is verified against the dependency sources at the pinned
versions in `go.mod` (`cc-go-sdk v0.0.0-20261123142719-ca5d3579d23d`, replaced
to `/workspaces/cc-go-sdk`). The implementer needs only
`actions/link/update-bfile-skip-dss.go` plus this section.

*Symbols under test (from `update-bfile-skip-dss.go`):*
- `UpdateBfileSkipDSSAction` — exported; embeds `cc.ActionRunnerBase`, field
  `ModelDir string`.
- `Run() error` — the only method. No helpers; no unexported functions (the
  test could live in `actions_test` too, but use `package actions` to match the
  sibling tests and to reference `SKIPDSS` directly).
- `SKIPDSS` — package-level `const`, `"Extra Commands\n1\nSKIP_HDF_DSS"`.

*`cc` types (cc-go-sdk, pinned version):*
- `cc.Action{Type, Description string, IOManager cc.IOManager}` — `Action`
  embeds `IOManager` (payload.go).
- `cc.IOManager{Attributes cc.PayloadAttributes, …}` — `Attributes` is
  `map[string]any` (payload.go:125-126, payload-attributes.go:15).
- `cc.ActionRunnerBase{ActionName string, …, Action cc.Action}` (pluginmanager.go:105).
- `GetStringOrFail(name string) string` on `PayloadAttributes`
  (payload-attributes.go:94). **Sharp edge:** missing/mistyped value →
  `log.Fatalf` → process abort (see construction note above).
- `cc.Action` / `IOManager` / `ActionRunnerBase` are the only `cc` identifiers
  the test file references.

*`actions` helpers (same module, same import as the action):*
- `actions.MODEL_DIR` — package-level `var` (Change A implemented); read at
  call time in `Run()` when `ModelDir == ""`. Swap it with save/restore, not
  `t.Setenv` (it is initialized once at import).
- `actions.FileExists(path string) bool` — plain existence check; no
  semantics beyond "does the path exist".

*Existing test helper (same package, no import):*
- `copyFile(t *testing.T, src, dest string)` in
  `actions/link/helpers_test.go` — stages the fixture into the temp dir.

*File staging pattern:*
- `modelDir := t.TempDir()`
- `copyFile(t, "testdata/update-bfile-skip-dss/src.b01", filepath.Join(modelDir, "src.b01"))`
- idempotency seed: after `copyFile`, read the staged bytes and
  `os.WriteFile(staged, append(orig, append([]byte("\n"), SKIPDSS...)), 0600)`
  (or build the slice with `concatBytes`).
- missing-file test: skip staging entirely; `modelDir` stays empty.
- `setModelDir(t, dir)` is **already defined** in `refline-to-bc_test.go`
  (same package) — reuse it, do not redefine.

*Minimal skeleton:*

```go
//go:build unit

package actions

import (
    "os"
    "path/filepath"
    "strings"
    "testing"

    cc "github.com/usace-cloud-compute/cc-go-sdk"
)

const skipDSSDir = "testdata/update-bfile-skip-dss"

// NOTE: setModelDir(t, dir) is already defined in refline-to-bc_test.go
// (same package) — reuse it, do not redefine it here.

// newSkipDSSRunner builds the runner with bFile "src.b01" and the given ModelDir.
// Returns a pointer: Run has a pointer receiver.
func newSkipDSSRunner(modelDir string) *UpdateBfileSkipDSSAction {
    return &UpdateBfileSkipDSSAction{
        ActionRunnerBase: cc.ActionRunnerBase{
            ActionName: "update-bfile-skip-dss",
            Action: cc.Action{
                Type:        "update-bfile-skip-dss",
                Description: "update bfile",
                IOManager: cc.IOManager{
                    Attributes: cc.PayloadAttributes{"bFile": "src.b01"},
                },
            },
        },
        ModelDir: modelDir,
    }
}

func TestUpdateBfileSkipDSS_AppendsBlock(t *testing.T) {
    modelDir := t.TempDir()
    staged := filepath.Join(modelDir, "src.b01")
    copyFile(t, filepath.Join(skipDSSDir, "src.b01"), staged)
    orig, _ := os.ReadFile(staged)
    if strings.Contains(string(orig), SKIPDSS) {
        t.Fatalf("fixture unexpectedly already contains the SKIPDSS block") // non-tautology guard
    }
    if err := newSkipDSSRunner(modelDir).Run(); err != nil {
        t.Fatalf("Run: %v", err)
    }
    got, _ := os.ReadFile(staged)
    if want := append(append([]byte{}, orig...), append([]byte("\n"), []byte(SKIPDSS)...)); string(got) != string(want) {
        t.Fatalf("content mismatch:\ngot:  %q\nwant: %q", got, want)
    }
    if n := strings.Count(string(got), SKIPDSS); n != 1 {
        t.Fatalf("SKIPDSS appears %d times, want 1", n)
    }
    // NOTE: do NOT assert file mode 0600 — os.WriteFile's mode argument is
    // ignored when the file already exists, so the staged mode (0644) is kept.
}

func TestUpdateBfileSkipDSS_Idempotent(t *testing.T) {
    modelDir := t.TempDir()
    staged := filepath.Join(modelDir, "src.b01")
    copyFile(t, filepath.Join(skipDSSDir, "src.b01"), staged)
    orig, _ := os.ReadFile(staged)
    seeded := append(append([]byte{}, orig...), append([]byte("\n"), []byte(SKIPDSS)...)...)
    if err := os.WriteFile(staged, seeded, 0600); err != nil { t.Fatal(err) }
    if err := newSkipDSSRunner(modelDir).Run(); err != nil { t.Fatalf("Run: %v", err) }
    got, _ := os.ReadFile(staged)
    if string(got) != string(seeded) { t.Fatalf("file changed though SKIPDSS already present:\n%s", got) }
    if n := strings.Count(string(got), SKIPDSS); n != 1 { t.Fatalf("SKIPDSS appears %d times, want 1", n) }
}

func TestUpdateBfileSkipDSS_MissingBFile(t *testing.T) {
    modelDir := t.TempDir() // nothing staged
    runner := newSkipDSSRunner(modelDir)
    runner.Action.Attributes["bFile"] = "missing.b01"
    err := runner.Run()
    if err == nil { t.Fatal("expected error for missing bFile") }
    for _, want := range []string{"was not found in local directory", "copy-local", filepath.Join(modelDir, "missing.b01")} {
        if !strings.Contains(err.Error(), want) { t.Fatalf("error %q does not contain %q", err, want) }
    }
}

func TestUpdateBfileSkipDSS_ModelDirFallback(t *testing.T) {
    modelDir := t.TempDir()
    copyFile(t, filepath.Join(skipDSSDir, "src.b01"), filepath.Join(modelDir, "src.b01"))
    setModelDir(t, modelDir)
    runner := newSkipDSSRunner("") // ModelDir field left empty -> falls back to actions.MODEL_DIR
    if err := runner.Run(); err != nil { t.Fatalf("Run: %v", err) }
    got, _ := os.ReadFile(filepath.Join(modelDir, "src.b01"))
    if !strings.HasSuffix(string(got), SKIPDSS) { t.Fatalf("fallback path did not append SKIPDSS") }
}
```

*What the implementer does NOT need to read:* the rest of `actions/`,
`ras/`, `fragilitycurve/`, other test files (except `helpers_test.go` for the
`copyFile` signature), or the cc-go-sdk internals (the type shapes and the
`log.Fatalf` sharp edge are stated above). The only production file to read is
`actions/link/update-bfile-skip-dss.go`.
