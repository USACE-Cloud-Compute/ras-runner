# ras-runner test plans — authoring guide

This file tells a **planner agent** how to turn one production source file into a
self-contained per-test plan that an **implementer agent** can code up without
reading anything else. It is the codified version of the conversation that
produced `column-to-bc.md` (the gold-standard plan).

Read **this file + `GENERAL.md` + exactly one production source file**, and emit
**one** per-test plan. Do not read the rest of the codebase; if a fact is not in
those three sources, verify it in the dependency module cache (`go env
GOMODCACHE`) and record it in the plan's appendix.

> **Roles.**
> - *Planner* reads: this file, `GENERAL.md`, one production `.go` file.
>   Produces: `docs/plans/test/<name>.md`.
> - *Implementer* reads: `GENERAL.md` + that one `<name>.md` **only**. Never the
>   production file, never the codebase, never this file. The plan must be
>   sufficient for that reader. That constraint is the whole point.

`column-to-bc.md` is the worked example. When in doubt about what "enough
detail" means, open it and match the level, not the topic.

---

## 1. The authoring procedure

Work through these in order. Each produces a section of the plan.

### Step 1 — Read the production file top to bottom

Read the single production file the test targets (and only that one). Note the
registered action name (`cc.ActionRegistry.RegisterAction("…")`), the action
struct, its `Run()`, and any helper functions `Run()` delegates to.

### Step 2 — Decompose logic vs. adapter

Separate the **pure logic** (functions that can be called directly with plain
arguments and no `cc.PluginManager`) from the **adapter** (`Run()`, which parses
attributes, resolves data sources, and delegates). This split drives the whole
plan:

- **Pure logic** → `unit`-tagged direct tests. No SDK, no env, no CC vars.
- **Adapter `Run()`** → usually **one** `integration`/`fixture` test scoped to
  wiring concerns only (attribute parsing, data-source resolution, delegation).
  Do **not** re-assert the migrated/computed values in the adapter test — that
  is the logic test's job.

State explicitly whether a production refactor is needed to make the logic
reachable. If the logic is already isolated (as in `column-to-bc`), say
"**No production refactor is needed**". If a helper is unexported, note that the
test file must be in the **same package** (`package <pkg>`), not `<pkg>_test`.

### Step 3 — Inventory attributes

For every `Action.Attributes.Get*` call in `Run()`, record:

- **name** (the literal string, e.g. `"column_index"`),
- **type** (string / float / bool / map),
- **required vs. optional** (`GetString` = required; `GetStringOrDefault` =
  optional, with the default value),
- **semantics** — especially 1-based vs 0-based indexes, and any special-case
  shortcut (e.g. `timeval <= 0.0` returns row 0 with no matching).

These go into the "How the action works" section and drive the fixture/payload.

### Step 4 — Trace every branch and error path

Walk `Run()` and each helper. For each conditional/branch, record:

- the **exact error string** returned (copy it verbatim — the implementer
  asserts on it with `strings.Contains`),
- the **condition** that triggers it,
- which test covers it.

If a branch is unreachable with the real fixtures (e.g. "the real files' times
all match, so the no-match path needs a synthetic file"), say so and specify how
to synthesize the input (see Step 7).

### Step 5 — Classify every `cc.PluginManager` API the action calls

This is the step that separates a usable plan from a stub. For each
`pm.<Method>` (or `ca.PluginManager.<Method>`) call, classify it:

- **Pure in-memory lookup** (no store session needed):
  `GetStore`, `GetInputDataSource`, `GetOutputDataSource`, `GetDataSource`.
  These are slice lookups over the `IOManager` (cc-go-sdk `payload.go`). The
  `GENERAL.md` Section 4 recipe (build `pm` from a disk-loaded payload, no
  `CcStore`, no `CC_*` env) **applies**.
- **Store-backed** (needs a connected `Session`): `GetReader`, `GetWriter`,
  `Get`, `Put`, `Copy`, `CopyFileToRemote`. These go through
  `store.Session.(FileDataStore)` and require the store to be **connected**
  (populated `Session`) via `cc.ConnectStores`. For an `FS`/BlockFS store the
  connect is env-free (`Connect` reads `params.root` only), so the test can still
  run without `CC_*` env — but the payload must carry a real `FS` store and the
  staged files must exist under that store's `root`.

> This is exactly the gap the old `copy-inputs-action.md` stub had: it used
> `GetReader` (store-backed) but the plan never said so, so an implementer
> would wrongly assume the "no session" recipe applies. **Always state which
> class the action falls into and what that implies for setup.**

### Step 6 — Find the wrinkles

Scan for the things that make a naive test fail. Record each in the plan:

- **Raw path reads** — does a helper read `Paths["<key>"]` **raw** (no
  `GetAbsolutePath` store-root prepending)? If so, the `Run()` test must set that
  path to an **absolute staged path in-memory** before building `pm`, or the
  relative path resolves against the test CWD and is not found. (column-to-bc's
  `MigrateColumnData` is the known case.)
- **`MODEL_DIR` vs `ModelDir`** — does the action write to
  `actions.MODEL_DIR` (override with `t.Setenv("MODEL_DIR", tmp)`, `GENERAL.md`
  Change A) or to its own `ModelDir` field (set the field directly)?
- **Package-level globals** — e.g. `writerAccumulator` needs `Reset()` between
  tests (`GENERAL.md` Change C).
- **Unexported helpers** — force the test into the same package.
- **Side effects the action does not return** — e.g. an action that writes a
  file to disk or a store but only returns `nil`; the assertion must re-read the
  destination to verify.

### Step 7 — Specify fixtures concretely

A fixture spec is not "a results HDF5 with a Flow dataset". For each fixture:

- **path** (checked-in under `<pkg>/testdata/<action>/`, or a real RAS file in
  `testData/` per `GENERAL.md` Section 5),
- **exact HDF5 dataset/group paths**, **dimensions**, **dtype**, **row count**,
- **provenance** (which real file it was extracted from, and how — e.g.
  `h5copy -p`),
- **a non-tautology note**: the destination must hold data that is *different*
  from the source, so the post-condition assertion proves mutation rather than
  being vacuously true. State a concrete differing row (e.g. "row 5: dest
  `50.4956` vs source `0.001292`").

For error paths the real fixtures can't reach, specify **synthetic** files built
at test time with `go-hdf5` (preferred — self-contained) or committed as tiny
fixtures if the write API fights you. Name the exact values (e.g. `Time =
[5.0, 6.0]` so `Time[0] != 0`).

If the test needs a `cc.Payload`, name the fixture file and either point at an
existing one under `testData/actions/…` or **specify the exact field edits** to a
copy (as `column-to-bc.md` lists four edits to its payload). If no payload
exists, the plan must say the implementer authors it and give the required
`actions[].type` and `actions[].attributes` shape.

### Step 8 — Write the verification matrix

A table mapping **each concern** (correct column selected, time matching works,
no-match error path, shortcut preserved, dest resolved via `MODEL_DIR`, …) to
**the named test** that catches it. If a concern has no test, either add one or
flag it as a gap. This is the coverage proof the stub plans lack.

### Step 9 — Write the self-contained appendix

The appendix lets the implementer code without reading other code. Include:

- **Functions under test** — exact signatures, exported vs unexported, which
  argument is a bare name vs a resolved path.
- **Verified dependency API surface** — the exact methods the implementer calls
  on `go-hdf5` / `cc-go-sdk`, with signatures and gotchas, **verified against the
  pinned versions in `go.mod`** (read them in `go env GOMODCACHE`, do not guess).
  Call out the sharp edges (e.g. `ReadRow` requires a dest slice pre-allocated
  to the full column count or it panics).
- **A minimal skeleton** — the shape of the test file(s): package, build tags,
  the constants (dataset paths), one fully-sketched test, and the rest as
  `// …` comments. Shape, not full implementation.
- **"What NOT to read"** — the explicit scope boundary: the only production file
  to read, and confirmation that the rest of the codebase / SDK internals are
  covered by the appendix.

---

## 2. Required sections (checklist)

Every per-test plan must contain all of these, in this order. A plan missing any
is incomplete.

1. **Header** — test file (new/replace), package (+ why, e.g. same-package for
   unexported symbols), the single production file under test, fixture locations.
2. **How the action works (verified from source)** — attribute inventory
   (Step 3), control-flow branches, exact error strings (Step 4).
3. **Testing strategy** — the logic/adapter split and why; which tier(s);
   whether a production refactor is needed (Step 2).
4. **Tier / tag split** — which tests are `unit` vs `fixture` vs
   `integration`, and the env each needs.
5. **Fixtures** — concrete spec per Step 7, including the non-tautology note and
   payload provenance/edits.
6. **Setup** — env (`t.Setenv`), `t.TempDir` staging, `cc.PluginManager`
   construction (cite `GENERAL.md` Section 4 and state which API class applies,
   Step 5), and any wrinkles (Step 6).
7. **Test cases** — named (`TestX_Y`), grouped by function, each with its
   inputs and the exact assertion (values, `1e-3` tolerance, `strings.Contains`
   on the error).
8. **Synthetic data** — how error-path inputs are built (Step 7).
9. **Verification matrix** — concern → test (Step 8).
10. **cc-go-sdk construction note** — confirm the recipe suffices; state the
    wrinkle; name any `cc-go-sdk` dependency (e.g. `ConnectStores`) and the
    `replace`/`require` policy.
11. **Appendix** — self-contained implementation notes + skeleton + "what NOT to
    read" (Step 9).

---

## 3. Definition of Done

A plan is done when **all** of the following hold:

- It contains every section in the checklist above.
- Every attribute, branch, and error string in the production file is named with
  its exact value/string.
- The logic/adapter split is stated with a justification, and a production
  refactor is explicitly ruled in or out.
- Each `cc.PluginManager` API the action uses is classified (pure lookup vs
  store-backed) and the setup reflects it.
- There is a verification matrix with no uncovered concern (or gaps flagged).
- Fixtures are concrete (paths, dims, dtype, provenance) with a non-tautology
  note, and the payload is located or fully specified.
- The appendix gives the verified dependency API surface and a skeleton, so the
  implementer never needs to open the codebase.

The 15-line stubs in this directory (`copy-inputs-action.md`, `refline-to-bc.md`,
`hdf-to-hdf.md`, …) fail this Definition of Done. They are the *before*;
`column-to-bc.md` is the *after*.

---

## 4. Anti-patterns (what the stubs did wrong)

- **"Covers `X.Run`" with no decomposition.** No logic/adapter split, so the
  plan can't say what is tested where.
- **No verification matrix.** Coverage is asserted, not proven.
- **Vague fixtures.** "a results HDF5 with a Flow dataset" — no path, dims,
  dtype, provenance, or non-tautology.
- **Assuming the "no session" recipe applies** when the action uses store-backed
  APIs (`GetReader`/`GetWriter`/`CopyFileToRemote`). Step 5 exists to prevent
  this.
- **No payload provenance.** The plan never says where the `cc.Payload` comes
  from or that one must be authored.
- **Missing the wrinkles.** Raw `Paths[k]` reads, `MODEL_DIR` vs `ModelDir`,
  `writerAccumulator.Reset()`, same-package requirement.
- **Unverified API references.** Citing a `go-hdf5`/`cc-go-sdk` signature from
  memory instead of the pinned version in the module cache.

---

## 5. Worked example

`column-to-bc.md` is the reference. Three of its sections, annotated, show why
each earned its detail:

- **"How the action works (verified from source)"** lists `column_index` as
  *string, 1-based* and `time_tolerance` with its default and the `timeval <= 0.0`
  shortcut. Without the 1-based note, an implementer writes a golden against the
  wrong column and the off-by-one guard test (`col1 != Flow[i][5]`) never fires.
- **Step 5 / "cc-go-sdk construction" note** states that `MigrateColumnData`
  reads `Paths["hdf"]` **raw** (no store-root prepend) and therefore the `Run()`
  test must set an **absolute** staged path in-memory. This is the single most
  likely cause of a "file not found" test failure that a stub plan would not
  surface.
- **Verification matrix** maps "correct column selected (1-based)" to two tests,
  so an implementer who only writes one of them is caught by the plan, not by
  code review.

Match that granularity for every plan.
