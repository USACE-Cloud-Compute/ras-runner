# Addendum — `actions/link/update-breach-data_test.go`

> **Read `docs/plans/test/update-breach-data.md` (the plan) and
> `GENERAL.md` first.** This addendum records what the *implementation* found
> that the plan did not anticipate, the answer to a maintainer question about
> the test's complexity, and the current state of the test suite. It does **not**
> change the plan; it amends it with ground truth from a working run.

- **Test file:** `actions/link/update-breach-data_test.go` — implemented (replaced
  the stale stub).
- **Production file under test:** `actions/link/update-breach-data.go` — **NOT
  modified.** No production code was changed.
- **Fixture used for the HDF5 input:** `actions/link/testdata/update-breach-data/src.hdf`
  (the small checked-in extract, per the `testdata/` convention in `GENERAL.md`
  §3), not the large `testData/lewisville.p01.tmp.hdf` named by the plan.

---

## 1. What is correct in the plan (confirmed by implementation)

The plan's description of the action's **wiring** is accurate and all of it is
implemented and passing:

- Registered name `update-breach-bfile`; runner constructed **directly**
  (`UpdateBfileAction{ActionRunnerBase: cc.ActionRunnerBase{...}, ModelDir: ...}`)
  with **no** `cc.PluginManager` — the action reads only `Action.Attributes`
  (`cc.PayloadAttributes`) and the `ModelDir` field.
- The three attributes `bFile` / `geoHdfFile` / `fcFile` and their exact error
  strings (E1–E7 in the plan) are all asserted and pass.
- The **silent-skip** contract (unknown fragility `location` is logged, not
  returned, and the b-file is rewritten byte-for-byte identical) is implemented
  as `TestUpdateBfileAction_Run_SkipsUnknownLocations` and passes.
- The **payload-driven** wiring test (`TestUpdateBfileAction_Run_FromPayload`)
  loads the reference `cc.Payload`, repoints its attributes in-memory, and
  confirms `Run()` accepts the shape and rewrites the b-file. It passes.
- The `ModelDir` field resolution (not `MODEL_DIR` env) is exercised by every
  test.

These eight tests are clean and do **not** depend on any workaround.

---

## 2. What is wrong / incomplete in the plan

### 2.1 The plan assumes a lossless b-file round-trip. It is not.

The plan states the action "re-serializes the in-memory blocks with exactly one
cell changed" and that the test should "re-`InitBFile` the staged copy" after
`Run()`. That assumption **does not hold** for the checked-in fixtures, because of
two real production bugs in the `ras` package (the user confirmed this code is
"known to work" in production; we did **not** modify it):

- **`getBreachRows` stale-line bug** (`ras/breachData.go`). Already flagged in
  `zz-notes.txt` line 62: *"getBreachRows only handles first breach block (silent
  data loss)."* After appending the row it just split, the loop decides whether to
  continue by testing the **previous** row's text, not the row just read. This
  mis-parses block boundaries.
- **Blank trailing row in `DamBreachOverlapDem.b01`.** That file's breach block
  ends with a blank "0" (stored-ordinates count) line. The parser splits it into an
  empty row; `BreachData.ToBytes()` re-emits the empty row as a bare `"\n"`; and
  `InitBFile` **panics** (`rowIsNotAHeader` indexes `row[0]` on an empty string)
  when re-reading the amended file.
- **`multiDamBreach.b01` has no trailing newline**, while `Write()` always
  terminates every row with `\n`. The rewrite is therefore not byte-identical to
  the original.

**Consequence:** the two happy-path tests
(`TestUpdateBfileAction_Run_AmendsBreachElevation`,
`TestUpdateBfileAction_Run_SingleBreach`) are **blocked** by this production bug,
not by any flaw in the action under test. The test file therefore contains a
`normalizeBFileForRoundTrip` helper (test-side only) that pads the offending blank
line / adds the trailing newline so the round trip is lossless, and a defensive
`recover`/`t.Fatal` around the post-`Run()` re-read in `SingleBreach` so the suite
fails gracefully instead of panicking the whole binary.

### 2.2 The plan's primary fixtures do not exist or do not line up.

- `Duwamish_17110013.g01.hdf` (the plan's "primary" geo file) is **absent from
  `testData/`** — it is in the "to acquire" list (§5.2 of `GENERAL.md`).
- The small checked-in `src.hdf` (the one actually used) maps
  `nid_tx00008 → SNetID 2` and `nid_tx00008_2 → SNetID 3`. But
  `multiDamBreach.b01`'s breach structures are SNetID **3** and **6** — so only
  SNetID 3 (via `nid_tx00008_2`) can be amended, and the fragility JSON must be
  crafted to name a `location` the geo file actually maps. The plan's claim that
  `failure_elevations.json` "actually amends the b-file" against this geo file is
  **false**; the test writes a small synthetic fragility JSON whose `location`
  matches the geo file's `Connection` values instead.

---

## 3. Answer to the maintainer question

> *"Is the test suite excessively complicated? Is the spec incorrect? What is
> wrong?"*

**Is the complexity necessary?** No — not for a correct parser. The action under
test is simple (read 3 files, amend one cell, write back), and the eight
wiring/error/silent-skip/payload tests are straightforward and pass. The
"excessive" part — the `normalizeBFileForRoundTrip` helper, the defensive
re-read, the synthetic fragility JSON — is a **workaround for a production
parser bug**, not a test-design choice. If `getBreachRows` were fixed
(one-line: test the row just read, not the previous one) and the trailing-newline
quirk handled, that workaround disappears and the happy-path tests are ~10 lines
each of "stage, run, re-read, assert."

**Is the spec incorrect?** Partially. The wiring/error-path/silent-skip/payload
spec is accurate. The **fixture list** and the **lossless-round-trip assumption**
are wrong (see §2.1 and §2.2).

**What is wrong?** A production bug in `ras/breachData.go` (`getBreachRows`
stale-line) plus mismatched/absent fixtures — **not** the test. The test is
doing two jobs it shouldn't have to do: working around the parser bug *and*
asserting the action.

**Recommendation (not taken, per "do not modify production code"):** the clean fix
is a one-line `getBreachRows` change. That is a production change the user is
reluctant to make because the code is "known to work" in production, so the
workaround is left in the test and the two happy-path tests are documented as
blocked-by-known-bug.

---

## 4. Current state of the suite

| Test | Status | Notes |
|---|---|---|
| `TestUpdateBfileAction_Run_MissingBFile` | PASS | E1 copy-local error |
| `TestUpdateBfileAction_Run_MissingGeoHDFAttribute` | PASS | E3 |
| `TestUpdateBfileAction_Run_GeoHDFNotReadable` | PASS | E4 wrapped error |
| `TestUpdateBfileAction_Run_MissingFcFileAttribute` | PASS | E5 |
| `TestUpdateBfileAction_Run_FcFileNotFound` | PASS | E6 |
| `TestUpdateBfileAction_Run_FcFileBadJSON` | PASS | E7 |
| `TestUpdateBfileAction_Run_SkipsUnknownLocations` | PASS | silent-skip, byte-identical |
| `TestUpdateBfileAction_Run_FromPayload` | PASS | payload-driven wiring |
| `TestUpdateBfileAction_Run_AmendsBreachElevation` | **FAIL (blocked)** | blocked by `getBreachRows`/`Write` round-trip bug; amendment is not observably applied on re-read |
| `TestUpdateBfileAction_Run_SingleBreach` | **FAIL (blocked)** | `InitBFile` panics on the amended file; now caught and turned into a `t.Fatal` (no binary abort) |

**Build tag:** the file carries no build tag, so it compiles under the default
(`unit`) build like the sibling `column-to-bc_test.go`. It is **not**
`//go:build fixture`, because it does **not** use `internal/testutil` or
`RAS_RUNNER_TEST_DATA` for its HDF5 — it resolves the HDF5 from the package-local
`testdata/update-breach-data/src.hdf` (the `GENERAL.md` §3 self-contained
convention). The `.b01` fixtures are still pulled from the `testData/` root via a
local `requireFixture` + a small local test-data-dir resolver, so a missing
`testData/` produces a skip (not a failure) for the tests that need them.

---

## 5. What the implementer did **not** do

- Did **not** modify `actions/link/update-breach-data.go`, `ras/breachData.go`,
  `ras/bFile.go`, or any other production file.
- Did **not** add the `//go:build fixture` tag or switch to `internal/testutil`,
  because the HDF5 fixture is self-contained under the package `testdata/` dir.
- Did **not** acquire `Duwamish_17110013.g01.hdf` (absent); used `src.hdf` instead.
