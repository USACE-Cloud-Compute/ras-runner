package utils

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"ras-runner/internal/actions"

	"github.com/usace-cloud-compute/go-hdf5"
)

// crtSrcDir is the committed fixture dir for this test (Section 3 convention:
// testdata/ in the package dir; no RAS_RUNNER_TEST_DATA involved).
const crtSrcDir = "testdata/create-ras-tmp"

// wantAttrs are the four root scalar-string attributes MakeRasHdfTmp copies,
// in copy order.
var wantAttrs = []string{"File Type", "File Version", "Projection", "Units System"}

// copyFile copies a local file. Used to stage fixtures into temp dirs so the
// tests never read the committed fixtures in place.
func copyFile(t *testing.T, src, dest string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.WriteFile(dest, b, 0644); err != nil {
		t.Fatalf("write %s: %v", dest, err)
	}
}

// stageCrtSrc copies the named committed fixture into a fresh temp dir and
// returns its absolute path (MakeRasHdfTmp opens src raw). Skips the test if
// the fixture is absent.
func stageCrtSrc(t *testing.T, name string) string {
	t.Helper()
	fixture := filepath.Join(crtSrcDir, name)
	if _, err := os.Stat(fixture); err != nil {
		t.Skipf("fixture %s not found: %v", fixture, err)
	}
	src := filepath.Join(t.TempDir(), name)
	copyFile(t, fixture, src)
	abs, err := filepath.Abs(src)
	if err != nil {
		t.Fatalf("abs %s: %v", src, err)
	}
	return abs
}

// setModelDir points actions.MODEL_DIR at dir for the duration of the test.
// MODEL_DIR is a package-level var initialized once at import, so t.Setenv
// after import has no effect; the var is overridden directly and restored.
func setModelDir(t *testing.T, dir string) {
	t.Helper()
	origModelDir := actions.MODEL_DIR
	actions.MODEL_DIR = dir
	t.Cleanup(func() { actions.MODEL_DIR = origModelDir })
}

// openHdf opens an HDF5 file read-only, fataling on failure. Caller closes.
func openHdf(t *testing.T, path string) *hdf5.File {
	t.Helper()
	f, err := hdf5.OpenFile(path, hdf5.F_ACC_RDONLY)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	return f
}

// readRootAttr reads the named root scalar string attribute of f, mirroring
// the production read path (Attribute.Read(&s, T_GO_STRING)).
func readRootAttr(t *testing.T, f *hdf5.File, name string) string {
	t.Helper()
	rg, err := f.OpenGroup("/")
	if err != nil {
		t.Fatalf("open root group: %v", err)
	}
	defer rg.Close()
	a, err := rg.OpenAttribute(name)
	if err != nil {
		t.Fatalf("open attribute %q: %v", name, err)
	}
	defer a.Close()
	var s string
	if err := a.Read(&s, hdf5.T_GO_STRING); err != nil {
		t.Fatalf("read attribute %q: %v", name, err)
	}
	return s
}

// topLevelLinks returns the names of the root group's child links of f.
func topLevelLinks(t *testing.T, f *hdf5.File) []string {
	t.Helper()
	n, err := f.NumObjects()
	if err != nil {
		t.Fatalf("NumObjects: %v", err)
	}
	names := make([]string, 0, n)
	for i := uint(0); i < n; i++ {
		name, err := f.ObjectNameByIndex(i)
		if err != nil {
			t.Fatalf("ObjectNameByIndex(%d): %v", i, err)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// TestMakeRasHdfTmp_CopiesGroups is the primary coverage: MakeRasHdfTmp must
// copy exactly the three RasTmpDatasets — with real content, not just names —
// and nothing else. The dest is created fresh (empty) by MakeRasHdfTmp, so
// every link present in it is proof of the copy.
func TestMakeRasHdfTmp_CopiesGroups(t *testing.T) {
	modelDir := t.TempDir()
	setModelDir(t, modelDir)
	src := stageCrtSrc(t, "src.hdf")

	if err := MakeRasHdfTmp(src, "tmp.hdf"); err != nil {
		t.Fatalf("MakeRasHdfTmp: %v", err)
	}

	f := openHdf(t, filepath.Join(modelDir, "tmp.hdf"))
	defer f.Close()

	for _, g := range RasTmpDatasets {
		if !f.LinkExists(g) {
			t.Errorf("group %q not copied", g)
		}
	}

	// Marker dataset under each group: proves the group *contents* were
	// copied, not just the group names.
	markers := map[string]string{
		"Geometry":         "Geometry/Structures/Attributes",
		"Plan Data":        "Plan Data/Breach Data/Names",
		"Event Conditions": "Event Conditions/Meteorology/Attributes",
	}
	for _, m := range markers {
		if !f.LinkExists(m) {
			t.Errorf("marker dataset %q not copied", m)
		}
	}

	// Attribute-only group must also be present.
	if !f.LinkExists("Plan Data/Plan Information") {
		t.Errorf("group %q not copied", "Plan Data/Plan Information")
	}

	// Exactly the listed groups at the root: any extra top-level link is a
	// copy bug (the committed source has no other top-level group).
	got := topLevelLinks(t, f)
	want := append([]string{}, RasTmpDatasets...)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("top-level links = %v, want exactly %v", got, want)
	}
}

// TestMakeRasHdfTmp_CopiesRootAttributes asserts the four root attributes are
// copied with their *values* (not just present). The source carries distinct
// values per attribute, so an equality check is non-tautological.
func TestMakeRasHdfTmp_CopiesRootAttributes(t *testing.T) {
	modelDir := t.TempDir()
	setModelDir(t, modelDir)
	src := stageCrtSrc(t, "src.hdf")

	if err := MakeRasHdfTmp(src, "tmp.hdf"); err != nil {
		t.Fatalf("MakeRasHdfTmp: %v", err)
	}

	// Golden values read from the source fixture, not hardcoded.
	sf := openHdf(t, src)
	defer sf.Close()

	df := openHdf(t, filepath.Join(modelDir, "tmp.hdf"))
	defer df.Close()

	dr, err := df.OpenGroup("/")
	if err != nil {
		t.Fatalf("open dest root group: %v", err)
	}
	defer dr.Close()

	for _, name := range wantAttrs {
		want := readRootAttr(t, sf, name)
		if !dr.AttributeExists(name) {
			t.Errorf("dest root attribute %q missing", name)
			continue
		}
		got := readRootAttr(t, df, name)
		if got != want {
			t.Errorf("dest root attribute %q = %q, want %q", name, got, want)
		}
	}

	// Guard against the attribute checks being tautological: the source
	// values must be pairwise distinct.
	seenVals := map[string]string{}
	for _, name := range wantAttrs {
		v := readRootAttr(t, sf, name)
		if other, dup := seenVals[v]; dup {
			t.Errorf("source values for %q and %q are both %q; value assertion is tautological", other, name, v)
		}
		seenVals[v] = name
	}
}

// TestMakeRasHdfTmp_MissingAttributeSkipped pins the "only-if-present"
// behavior: a root attribute absent from the source is silently skipped —
// MakeRasHdfTmp returns nil, the other attributes are copied, and the missing
// one stays absent from the dest.
func TestMakeRasHdfTmp_MissingAttributeSkipped(t *testing.T) {
	modelDir := t.TempDir()
	setModelDir(t, modelDir)
	src := stageCrtSrc(t, "src-missing-attr.hdf")

	if err := MakeRasHdfTmp(src, "tmp.hdf"); err != nil {
		t.Fatalf("MakeRasHdfTmp: %v", err)
	}

	// Sanity: the committed fixture really lacks the attribute.
	sf := openHdf(t, src)
	srg, err := sf.OpenGroup("/")
	if err != nil {
		t.Fatalf("open src root group: %v", err)
	}
	if srg.AttributeExists("Units System") {
		t.Fatalf("fixture %s unexpectedly has %q; fixture is stale", src, "Units System")
	}
	srg.Close()
	sf.Close()

	df := openHdf(t, filepath.Join(modelDir, "tmp.hdf"))
	defer df.Close()
	dr, err := df.OpenGroup("/")
	if err != nil {
		t.Fatalf("open dest root group: %v", err)
	}
	defer dr.Close()

	for _, name := range []string{"File Type", "File Version", "Projection"} {
		if !dr.AttributeExists(name) {
			t.Errorf("dest root attribute %q not copied", name)
		}
	}
	if dr.AttributeExists("Units System") {
		t.Errorf("dest root attribute %q should not be present (absent in source)", "Units System")
	}
}

// TestMakeRasHdfTmp_MissingGroupErrors: a group listed in RasTmpDatasets but
// absent from the source is a hard error — the CopyTo for it fails and
// MakeRasHdfTmp returns the error.
func TestMakeRasHdfTmp_MissingGroupErrors(t *testing.T) {
	modelDir := t.TempDir()
	setModelDir(t, modelDir)
	src := stageCrtSrc(t, "src-missing-group.hdf")

	// Sanity: the committed fixture really lacks the group.
	sf := openHdf(t, src)
	if sf.LinkExists("Event Conditions") {
		t.Fatalf("fixture %s unexpectedly has group %q; fixture is stale", src, "Event Conditions")
	}
	sf.Close()

	if err := MakeRasHdfTmp(src, "tmp.hdf"); err == nil {
		t.Fatal("MakeRasHdfTmp: expected error for missing group, got nil")
	}
}

// TestMakeRasHdfTmp_DestOverwrite exercises the create-or-open else-branch: a
// dest file that already exists (valid, empty HDF5) is opened RDWR instead of
// created, and the copy still succeeds.
func TestMakeRasHdfTmp_DestOverwrite(t *testing.T) {
	modelDir := t.TempDir()
	setModelDir(t, modelDir)
	src := stageCrtSrc(t, "src.hdf")

	// Pre-create the dest as an empty valid HDF5 file so os.Stat finds it
	// and MakeRasHdfTmp takes the OpenFile(F_ACC_RDWR) branch.
	destPath := filepath.Join(modelDir, "tmp.hdf")
	pre, err := hdf5.CreateFile(destPath, hdf5.F_ACC_EXCL)
	if err != nil {
		t.Fatalf("pre-create dest: %v", err)
	}
	pre.Close()

	if err := MakeRasHdfTmp(src, "tmp.hdf"); err != nil {
		t.Fatalf("MakeRasHdfTmp: %v", err)
	}

	f := openHdf(t, destPath)
	defer f.Close()
	for _, g := range RasTmpDatasets {
		if !f.LinkExists(g) {
			t.Errorf("group %q not copied", g)
		}
	}
}
