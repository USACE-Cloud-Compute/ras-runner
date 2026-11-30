# create-ras-tmp test fixtures

## `src.hdf` — source RAS plan/TMP HDF5

Extracted from `testData/lewisville.p01.tmp.hdf` (a real HEC-RAS 6.4.1
plan/TMP file). Kept: the three top-level groups `MakeRasHdfTmp` copies
(`Geometry`, `Plan Data`, `Event Conditions`) with a small, representative
subtree under each, plus the four root scalar-string attributes the function
copies. Dropped: everything else (the full `Geometry` tree, precip grids,
hydrographs, …) to keep the fixture ~140 KB.

**Contents:**

- Root attributes (scalar, fixed-length C1 / `H5T_STRING` null-terminated,
  matching the on-disk layout real RAS files use — verified readable via the
  production path `Attribute.Read(&s, hdf5.T_GO_STRING)`):
  - `File Type` = `"HEC-RAS Geometry"`
  - `File Version` = `"HEC-RAS 6.4.1 June 2023"`
  - `Projection` = `"Projected (Meters)"`
  - `Units System` = `"English"`
- `Geometry/2D Flow Areas/Attributes` (compound, {1/Inf}),
  `Geometry/2D Flow Areas/Cell Info` ({1,2}),
  `Geometry/2D Flow Areas/Lewisville/Cells Minimum Elevation` ({28007/Inf}),
  `Geometry/Structures/Attributes` (compound, {2/Inf}),
  `Geometry/IC Points/Attributes` ({2/Inf}), `Geometry/IC Points/Points` ({2,2})
- `Plan Data/Breach Data/{Names,Bottom Widths,Side Slopes}` ({1} / {1} / {1,2}),
  `Plan Data/Plan Information` (group, attribute-only: 15 scalar string attrs,
  e.g. `Plan Name`, `Plan Title`, `Simulation Start Time`)
- `Event Conditions/Meteorology/Attributes` (compound, {1/Inf}),
  `Event Conditions/Unsteady/Initial Conditions/{IC Point Names,IC Point Elevations}` ({1})

All dataset/group **attributes and datatypes are preserved verbatim** from the
source file (`h5copy` copies them; no hand-editing of the HDF5 structure).

**Rebuild** (run from the repo root; needs the HDF5 C library for `h5copy`, and
Go with the pinned `go-hdf5` for the attribute setter — the repo's module cache
is enough):

```sh
SRC=testData/lewisville.p01.tmp.hdf
DEST=actions/utils/testdata/create-ras-tmp/src.hdf
rm -f "$DEST"
for o in \
  "Geometry/2D Flow Areas/Attributes" \
  "Geometry/2D Flow Areas/Cell Info" \
  "Geometry/2D Flow Areas/Lewisville/Cells Minimum Elevation" \
  "Geometry/Structures/Attributes" \
  "Geometry/IC Points/Attributes" \
  "Geometry/IC Points/Points" \
  "Plan Data/Breach Data/Names" \
  "Plan Data/Breach Data/Bottom Widths" \
  "Plan Data/Breach Data/Side Slopes" \
  "Plan Data/Plan Information" \
  "Event Conditions/Unsteady/Initial Conditions/IC Point Names" \
  "Event Conditions/Unsteady/Initial Conditions/IC Point Elevations" \
  "Event Conditions/Meteorology/Attributes"
do
  h5copy -p -i "$SRC" -o "$DEST" -s "/$o" -d "/$o" || { echo "FAILED: $o"; exit 1; }
done
# h5copy cannot copy group/attribute objects — set the four root attributes
# with a small Go helper (see hdr-tool below), then verify:
#   hdr-tool set    $DEST
#   hdr-tool verify $DEST
```

The attribute setter exists only as a one-off build tool (kept under
`/tmp/opencode/hdr-tool` while this repo builds). If you need it again, the
key facts are:

- datatype: `hdf5.T_C_S1.Copy()` + `SetSize(len(value) + 4)` (scalar)
- dataspace: `hdf5.CreateDataspace(hdf5.S_SCALAR)`
- on-disk bytes: **raw null-terminated value, no length header** — the
  go-hdf5 `T_GO_STRING` reader copies `STRSIZE` bytes and `GoString`s them; a
  4-byte length header (the variable-length-string layout) is misread as data.

## `src-missing-group.hdf` — error-path fixture (missing `Event Conditions`)

A byte-verbatim copy of `src.hdf` with the top-level `Event Conditions` group
removed. Everything else — the other two groups and their full subtrees, all
four root attributes — is identical to `src.hdf`. Used by
`TestMakeRasHdfTmp_MissingGroupErrors`: `MakeRasHdfTmp` must fail on the
`CopyTo` for the absent group.

## `src-missing-attr.hdf` — error-path fixture (missing `Units System`)

A byte-verbatim copy of `src.hdf` with the root `Units System` attribute
removed. Everything else — all three groups and their full subtrees, the other
three root attributes — is identical to `src.hdf`. Used by
`TestMakeRasHdfTmp_MissingAttributeSkipped`: `MakeRasHdfTmp` must return `nil`,
copy the other three attributes, and leave `Units System` absent.

**Why committed variants instead of in-test building:** the pinned `go-hdf5`
has no delete API (no `H5Ldelete`/`H5Adelete` bindings), so the source cannot be
trimmed *in Go*. The HDF5 C API does (`H5Ldelete`/`H5Adelete`), so the two
variants are produced by a tiny C one-off (below) as committed artifacts — the
same provenance path as `src.hdf`. The test therefore needs **no in-test HDF5
write path** (no cgo `writeScalarStringAttr` helper, no `Attribute.Write`
workaround); it only reads these committed fixtures and asserts on the
destination.

**Rebuild** (run from the repo root; needs `gcc` + the HDF5 C library headers
at `/usr/local/include`, as installed for the `h5copy`/`h5delete` tools):

```sh
DEST=actions/utils/testdata/create-ras-tmp
# tiny C helper: h5objdel <file> <path> [--attr <name>]
cat > /tmp/h5objdel.c <<'EOF'
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "hdf5.h"
int main(int argc, char **argv) {
    if (argc < 3) { fprintf(stderr, "usage: h5objdel <file> <path> [--attr <name>]\n"); return 2; }
    const char *fname = argv[1], *path = argv[2], *attr = NULL;
    for (int i = 3; i < argc - 1; i++) if (strcmp(argv[i], "--attr") == 0) attr = argv[i+1];
    herr_t rc; hid_t f = H5Fopen(fname, H5F_ACC_RDWR, H5P_DEFAULT);
    if (f < 0) { fprintf(stderr, "cannot open %s\n", fname); return 1; }
    if (attr) {
        hid_t loc = H5Oopen(f, path, H5P_DEFAULT);
        if (loc < 0) { fprintf(stderr, "cannot open %s\n", path); H5Fclose(f); return 1; }
        rc = H5Adelete(loc, attr); H5Oclose(loc);
    } else {
        rc = H5Ldelete(f, path, H5P_DEFAULT);
    }
    H5Fclose(f);
    if (rc < 0) { fprintf(stderr, "delete failed\n"); return 1; }
    return 0;
}
EOF
gcc -o /tmp/h5objdel /tmp/h5objdel.c -I/usr/local/include -L/usr/local/lib64 -lhdf5 -Wl,-rpath,/usr/local/lib64

cp "$DEST/src.hdf" "$DEST/src-missing-group.hdf"
/tmp/h5objdel "$DEST/src-missing-group.hdf" "/Event Conditions"

cp "$DEST/src.hdf" "$DEST/src-missing-attr.hdf"
/tmp/h5objdel "$DEST/src-missing-attr.hdf" "/" --attr "Units System"

# verify
h5ls "$DEST/src-missing-group.hdf"          # no "Event Conditions"
h5dump -A "$DEST/src-missing-attr.hdf" | grep 'Units System'   # (no match)
```

> Note: `h5delete` in HDF5 2.2 is a *whole-file* deleter (a wrapper around
> `H5Fdelete`), not an object deleter — it cannot remove a single group or
> attribute. The C helper above (or the HDF5 C API directly) is required.

## `payload-create-ras-tmp`

`cc.Payload` JSON for the `integration` `Run()` adapter test (see
`docs/plans/test/create-ras-tmp.md`, "Fixtures"). One `FS` store, one output
data source `remote_out` (path key `default` → `out.p04.tmp.hdf`), and one
`create-ras-tmp` action (`src: src.hdf`, `local_dest: out.p04.tmp.hdf`,
`save_to_remote: true`, `remote_dest: remote_out`). The committed
`parameters.root` is a placeholder (`/testing`); the tests overwrite it
in-memory with an absolute `t.TempDir()` path before `cc.ConnectStores`.
