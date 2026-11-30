package actions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ras-runner/internal/actions"

	cc "github.com/usace-cloud-compute/cc-go-sdk"
	"github.com/usace-cloud-compute/go-hdf5"
	"github.com/usace-cloud-compute/go-hdf5/util"
)

// r2bDir is the self-contained fixture directory for this action (Section 3 of
// GENERAL.md). The fixtures are small, checked in, and derived from the real RAS
// files (ray-roberts.p01.hdf results and lewisville.p01.tmp.hdf dest).
const r2bDir = "testdata/refline-to-bc"

// r2bSrcReflinePath is the reference-line group in src.hdf, containing the
// sibling datasets Name (string, 6 rows) and Flow (f32, 841x6).
const r2bSrcReflinePath = "Results/Unsteady/Output/Output Blocks/DSS Hydrograph Output/" +
	"Unsteady Time Series/Reference Lines"

// r2bSrcTimePath is the Time dataset sibling to the refline group, required by
// MigrateRefLineData (actions.TimePath).
const r2bSrcTimePath = "Results/Unsteady/Output/Output Blocks/DSS Hydrograph Output/" +
	"Unsteady Time Series/Time"

// r2bDestPath is the 2-D (841x2) f32 boundary-condition dataset in dest.hdf:
// col0 is the time, col1 is the existing BC value.
const r2bDestPath = "Event Conditions/Unsteady/Boundary Conditions/Flow Hydrographs/" +
	"2D: Lewisville BCLine: ray-roberts_to_lewisville_1"

// r2bReflineName is a refline name present in the fixture's Name dataset
// (index 5 of the 6-name set).
const r2bReflineName = "ray-roberts_to_lewisville_1|ray-roberts"

// TestMigrateRefLineData_Success is the primary coverage: the migrated dest
// col1 must equal the src refline Flow column for all rows, and col0 (time)
// must be preserved exactly.
func TestMigrateRefLineData_Success(t *testing.T) {
	requireFixture(t, r2bDir, "src.hdf")
	requireFixture(t, r2bDir, "dest.hdf")

	modelDir := t.TempDir()
	setModelDir(t, modelDir)
	destPath := r2bStageDest(t, modelDir, "dest.hdf")

	// Golden: refline Flow column, read from the fixture.
	golden, idx := r2bGolden(t, r2bReflineName)

	// Snapshot the pristine dest before migration.
	before0, before1 := r2bDestCols(t, destPath)

	err := MigrateRefLineData(
		filepath.Join(r2bDir, "src.hdf"),
		&cc.DataStore{StoreType: "FS"},
		r2bSrcReflinePath,
		"dest.hdf",
		r2bDestPath,
		r2bReflineName,
		false, // useRemote=false: read the local file, no S3
	)
	if err != nil {
		t.Fatalf("MigrateRefLineData: %v", err)
	}

	after0, after1 := r2bDestCols(t, destPath)
	if len(after0) != len(before0) || len(after1) != len(before1) {
		t.Fatalf("row count changed: before0=%d after0=%d before1=%d after1=%d",
			len(before0), len(after0), len(before1), len(after1))
	}
	for i := range after0 {
		// col0 (time) must be preserved exactly.
		if after0[i] != before0[i] {
			t.Fatalf("row %d: col0 changed from %v to %v", i, before0[i], after0[i])
		}
		// col1 must equal the golden refline Flow[i] exactly (same float32 value
		// read from the same file).
		if after1[i] != golden[i] {
			t.Fatalf("row %d: col1=%v want=%v (refline index %d)", i, after1[i], golden[i], idx)
		}
	}

	// The migration must have visibly changed the series (middle of the range).
	mid := len(after1) / 2
	if after1[mid] == before1[mid] {
		t.Errorf("row %d: col1 unchanged after migration (=%v); migration may be a no-op", mid, after1[mid])
	}
}

// TestMigrateRefLineData_UnknownRefline exercises the "invalid reference line"
// error path: a refline name not present in the fixture's Name dataset.
func TestMigrateRefLineData_UnknownRefline(t *testing.T) {
	requireFixture(t, r2bDir, "src.hdf")
	requireFixture(t, r2bDir, "dest.hdf")

	modelDir := t.TempDir()
	setModelDir(t, modelDir)
	r2bStageDest(t, modelDir, "dest.hdf")

	unknown := "not-a-refline"
	err := MigrateRefLineData(
		filepath.Join(r2bDir, "src.hdf"),
		&cc.DataStore{StoreType: "FS"},
		r2bSrcReflinePath,
		"dest.hdf",
		r2bDestPath,
		unknown,
		false,
	)
	if err == nil {
		t.Fatal("expected invalid reference line error, got nil")
	}
	want := "invalid reference line"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
	}
}

// TestReflineToBcRun_Adapter exercises the thin Run() adapter: it wires the
// cc-go-sdk PluginManager from the on-disk payload, stages the fixtures, runs
// the action, and asserts Run() returns nil and the dest file was modified. It
// deliberately does NOT assert on migrated values — that is
// MigrateRefLineData's job, already covered by the direct tests above.
func TestReflineToBcRun_Adapter(t *testing.T) {
	requireFixture(t, r2bDir, "src.hdf")
	requireFixture(t, r2bDir, "dest.hdf")

	payload := loadR2bPayload(t)

	modelDir := t.TempDir()
	destPath := r2bStageDest(t, modelDir, "dest.hdf")
	setModelDir(t, modelDir)

	// MigrateRefLineData reads Paths["hdf"] raw (no store-root prepending), so
	// the input path must be absolute; otherwise util.OpenFile resolves the
	// relative "src.hdf" against the test CWD and won't find it.
	//
	// GetInputDataSource("source") resolves the action-level input first (this
	// payload has both a payload-level and an action-level input named
	// "source"), so we must set the absolute path on the action-level input.
	srcPath, err := filepath.Abs(filepath.Join(r2bDir, "src.hdf"))
	if err != nil {
		t.Fatalf("abs src: %v", err)
	}
	payload.Actions[0].Inputs[0].Paths["hdf"] = srcPath

	// Set use-remote-reads=false so MigrateRefLineData opens the local file
	// directly (no S3/ROS3 driver). The plan calls for this: the test must open
	// the local file.
	payload.Actions[0].Attributes["use-remote-reads"] = "false"

	// The payload's destination Paths["hdf"] is "modified/lewisville.p01.tmp.hdf".
	// MigrateRefLineData resolves it relative to MODEL_DIR. We staged dest.hdf
	// directly under MODEL_DIR, so override the output path to match.
	payload.Actions[0].Outputs[0].Paths["hdf"] = "dest.hdf"

	runner := newR2bRunner(t, &payload)

	before, err := os.Stat(destPath)
	if err != nil {
		t.Fatalf("stat dest before: %v", err)
	}

	if runErr := runner.Run(); runErr != nil {
		t.Fatalf("Run: %v", runErr)
	}

	after, err := os.Stat(destPath)
	if err != nil {
		t.Fatalf("stat dest after: %v", err)
	}
	if before.ModTime().Equal(after.ModTime()) && before.Size() == after.Size() {
		t.Error("dest file was not modified by Run()")
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// setModelDir points actions.MODEL_DIR at dir for the duration of the test and
// restores the original value on exit. MODEL_DIR is a package-level var that is
// read once per call to MigrateRefLineData (destpath := actions.MODEL_DIR + ...),
// so overriding the var directly is effective even though it is initialized at
// import time.
func setModelDir(t *testing.T, dir string) {
	t.Helper()
	orig := actions.MODEL_DIR
	actions.MODEL_DIR = dir
	t.Cleanup(func() { actions.MODEL_DIR = orig })
}

// openR2bSrc opens the src.hdf fixture and returns the Time (f64, 841), Flow
// (f32, 841x6) and Name (string, 6) datasets plus the underlying file. The
// caller closes all four.
func openR2bSrc(t *testing.T) (*util.HdfDataset, *util.HdfDataset, *util.HdfDataset, *hdf5.File) {
	t.Helper()
	f, err := hdf5.OpenFile(filepath.Join(r2bDir, "src.hdf"), hdf5.F_ACC_RDONLY)
	if err != nil {
		t.Fatalf("open src.hdf: %v", err)
	}
	tm, err := util.NewHdfDataset(r2bSrcTimePath, util.HdfReadOptions{
		Dtype: reflect.Float64, File: f, ReadOnCreate: true,
	})
	if err != nil {
		f.Close()
		t.Fatalf("open Time: %v", err)
	}
	flow, err := util.NewHdfDataset(r2bSrcReflinePath+"/Flow", util.HdfReadOptions{
		Dtype: reflect.Float32, File: f, ReadOnCreate: true,
	})
	if err != nil {
		tm.Close()
		f.Close()
		t.Fatalf("open Flow: %v", err)
	}
	names, err := util.NewHdfDataset(r2bSrcReflinePath+"/Name", util.HdfReadOptions{
		Dtype:    reflect.String,
		Strsizes: util.NewHdfStrSet(39),
		File:     f,
		ReadOnCreate: true,
	})
	if err != nil {
		flow.Close()
		tm.Close()
		f.Close()
		t.Fatalf("open Name: %v", err)
	}
	return tm, flow, names, f
}

// r2bReadName reads the string value at row i of the Name dataset. The go-hdf5
// util HdfDataset.ReadRow, for a string dataset, appends one element per
// Strsizes column to the dest slice in addition to the dest's existing length.
// With a 1-column (39-byte) Strsizes set, reading into a 1-element slice
// yields a 2-element slice: index 0 is empty (the dest's original element,
// overwritten by the reflect append) and index 1 holds the trimmed name.
// We therefore read into a 1-element slice and return [1].
func r2bReadName(t *testing.T, names *util.HdfDataset, i int) string {
	t.Helper()
	row := make([]string, 1)
	if err := names.ReadRow(i, &row); err != nil {
		t.Fatalf("Name ReadRow(%d): %v", i, err)
	}
	if len(row) < 2 {
		t.Fatalf("Name ReadRow(%d): expected 2 elements, got %d", i, len(row))
	}
	return row[1]
}

// r2bFindNameIndex returns the row index of the Name dataset whose value equals
// want, or -1 if not found.
func r2bFindNameIndex(t *testing.T, names *util.HdfDataset, want string) int {
	t.Helper()
	for i := 0; i < names.Rows(); i++ {
		if r2bReadName(t, names, i) == want {
			return i
		}
	}
	return -1
}

// r2bFlowColumn returns column c (0-based) of the 2-D Flow dataset as a 1-D
// slice of length Rows().
func r2bFlowColumn(t *testing.T, flow *util.HdfDataset, c int) []float32 {
	t.Helper()
	col := make([]float32, flow.Rows())
	for i := 0; i < flow.Rows(); i++ {
		row := make([]float32, flow.Cols())
		if err := flow.ReadRow(i, &row); err != nil {
			t.Fatalf("Flow ReadRow(%d): %v", i, err)
		}
		col[i] = row[c]
	}
	return col
}

// r2bDestCols returns col0 (time) and col1 (BC value) of the dest dataset at
// the given absolute file path.
func r2bDestCols(t *testing.T, path string) ([]float32, []float32) {
	t.Helper()
	f, err := hdf5.OpenFile(path, hdf5.F_ACC_RDONLY)
	if err != nil {
		t.Fatalf("open dest %s: %v", path, err)
	}
	defer f.Close()
	d, err := util.NewHdfDataset(r2bDestPath, util.HdfReadOptions{
		Dtype: reflect.Float32, File: f, ReadOnCreate: true,
	})
	if err != nil {
		t.Fatalf("open dest dataset: %v", err)
	}
	defer d.Close()
	col0 := make([]float32, d.Rows())
	col1 := make([]float32, d.Rows())
	for i := 0; i < d.Rows(); i++ {
		row := make([]float32, d.Cols())
		if err := d.ReadRow(i, &row); err != nil {
			t.Fatalf("dest ReadRow(%d): %v", i, err)
		}
		col0[i], col1[i] = row[0], row[1]
	}
	return col0, col1
}

// r2bStageDest stages a copy of dest.hdf into modelDir under the given basename
// and returns its absolute path.
func r2bStageDest(t *testing.T, modelDir, base string) string {
	t.Helper()
	destPath := filepath.Join(modelDir, base)
	copyFile(t, filepath.Join(r2bDir, "dest.hdf"), destPath)
	return destPath
}

// r2bGolden reads the refline Flow column for the named refline from the fixture
// src.hdf, and returns the golden column plus the column index it came from.
func r2bGolden(t *testing.T, refline string) ([]float32, int) {
	t.Helper()
	tm, flow, names, f := openR2bSrc(t)
	defer tm.Close()
	defer flow.Close()
	defer names.Close()
	defer f.Close()

	idx := r2bFindNameIndex(t, names, refline)
	if idx < 0 {
		t.Fatalf("refline %q not present in fixture Name dataset; test is misconfigured", refline)
	}
	return r2bFlowColumn(t, flow, idx), idx
}

// loadR2bPayload decodes the refline-to-bc payload fixture from disk. No CcStore,
// no InitPluginManager, no CC_* env — the payload is a plain file.
func loadR2bPayload(t *testing.T) cc.Payload {
	t.Helper()
	// The reference payload lives under the repo-root testData/ tree (Section
	// 5.1); the self-contained HDF5 fixtures live in the package testdata/ dir.
	// The path below is resolved against the test CWD (the package dir), so the
	// payload is addressed relative to the repo root.
	b, err := os.ReadFile(filepath.Join("..", "..", "testData", "actions", "link", "refline-to-bc", "payload"))
	if err != nil {
		t.Fatalf("read payload: %v", err)
	}
	var payload cc.Payload
	if err := json.Unmarshal(b, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return payload
}

// newR2bRunner builds the ReflineToBc action from the payload the way production
// wires the PluginManager (but without a CcStore / CC_* env).
func newR2bRunner(t *testing.T, payload *cc.Payload) *ReflineToBc {
	t.Helper()
	cc.RegisterStoreTypes()
	if err := cc.ConnectStores(&payload.Stores); err != nil {
		t.Fatalf("ConnectStores: %v", err)
	}
	pm := &cc.PluginManager{Payload: *payload}
	pm.IOManager.SetParent(&pm.IOManager)
	for i := range pm.Actions {
		pm.Actions[i].IOManager.SetParent(&pm.IOManager)
	}
	return &ReflineToBc{
		ActionRunnerBase: cc.ActionRunnerBase{
			ActionName:    "refline-to-boundary-condition",
			Action:        pm.Actions[0],
			PluginManager: pm,
		},
	}
}
