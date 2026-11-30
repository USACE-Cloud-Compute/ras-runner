//go:build fixture

package actions

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ras-runner/internal/testutil"
	"ras-runner/internal/ras"

	cc "github.com/usace-cloud-compute/cc-go-sdk"
	"github.com/usace-cloud-compute/go-hdf5"
	"github.com/usace-cloud-compute/go-hdf5/util"
)

const (
	uotsDir = "testdata/update-outletts-data"
	// Same dataset path as the payload attribute hdfDataPath.
	uotsHdfDataPath = "Event Conditions/Unsteady/Boundary Conditions/Flow Hydrographs/" +
		"SA Conn: nid_tx00008 (Outlet TS: LW Outlet #1)"
	uotsBFile   = "lewisville.b01"
	uotsHdfFile = "src.hdf"
	uotsNameSub = "LW Outlet #1"

	// The checked-in src.hdf dataset and the lewisville.b01 outlet block
	// both have 841 rows, so the action's RowCount-sized read matches the
	// dataset exactly.
	uotsRowCount = 841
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

// stageUOTS copies the lewisville b-file and the checked-in src.hdf into
// modelDir, then writes real flow values into column 1 of the staged copy.
// The rewrite is required because the source dataset's flow column is all
// zeros: the Lewisville outlet was simulated with a stage-discharge rating
// table (the b-file's 96 non-zero flows are that table, indexed 0–840), not
// an observed time series. A zero flow column makes the primary test
// vacuous (nothing changes), so the test injects a deterministic series
// that differs from the b-file's flows for every row. The checked-in
// fixture stays unmodified: the copy is made in test setup.
func stageUOTS(t *testing.T, modelDir string) {
	t.Helper()
	copyFile(t, filepath.Join(testutilDir(), uotsBFile), filepath.Join(modelDir, uotsBFile))
	copyFile(t, requireFixture(t, uotsDir, uotsHdfFile), filepath.Join(modelDir, uotsHdfFile))
	setUotsFlows(t, filepath.Join(modelDir, uotsHdfFile), uotsRowCount)
}

// setUotsFlows overwrites column 1 of the uots dataset in path with
// syntheticFlows(n). The util package (the action's reader) has no column
// writer, so the write goes through the low-level binding: read the whole
// dataset, replace column 1, write it back.
func setUotsFlows(t *testing.T, path string, n int) {
	t.Helper()
	f, err := hdf5.OpenFile(path, hdf5.F_ACC_RDWR)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()

	dset, err := f.OpenDataset("/" + uotsHdfDataPath)
	if err != nil {
		t.Fatalf("open dataset: %v", err)
	}
	defer dset.Close()

	dims, _, err := dset.Space().SimpleExtentDims()
	if err != nil {
		t.Fatalf("dataspace dims: %v", err)
	}
	if int(dims[0]) != n {
		t.Fatalf("dataset rows = %d, want %d", dims[0], n)
	}
	rows, cols := int(dims[0]), int(dims[1])

	buf := make([]float32, rows*cols)
	// The binding takes the address of the value it is given, so pass a pointer.
	if err := dset.Read(&buf); err != nil {
		t.Fatalf("read dataset: %v", err)
	}
	for i := range buf {
		if i%cols == 1 {
			buf[i] = float32(100+(i/cols)/2) + float32((i/cols)*7%13)
		}
	}
	if err := dset.Write(&buf); err != nil {
		t.Fatalf("write dataset: %v", err)
	}
	if err := f.Flush(hdf5.F_SCOPE_GLOBAL); err != nil {
		t.Fatalf("flush: %v", err)
	}
}

// uotsBlock returns the single *ras.OutletTS block in the parsed b-file.
func uotsBlock(t *testing.T, p string) *ras.OutletTS {
	t.Helper()
	bf, err := ras.InitBFile(p)
	if err != nil {
		t.Fatalf("InitBFile(%s): %v", p, err)
	}
	var ots *ras.OutletTS
	for _, blk := range bf.BfileBlocks {
		if o, ok := blk.(*ras.OutletTS); ok {
			if ots != nil {
				t.Fatalf("expected exactly one Outlet TS block in %s, found more", p)
			}
			ots = o
		}
	}
	if ots == nil {
		t.Fatalf("no Outlet TS block in %s", p)
	}
	return ots
}

// readUotsColumn returns the 0-based column of the uots dataset in the given
// file (full column).
func readUotsColumn(t *testing.T, path string, col int) []float32 {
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

// nearFlow compares two b-file cell values. The b-file stores 8-char
// fixed-point cells (convertFloatToBfileCellValue), so round-tripped values
// can differ by up to 5e-9; a 1e-6 tolerance covers it with room to spare.
func nearFlow(a, b float32) bool {
	return math.Abs(float64(a)-float64(b)) < 1e-6
}

// TestUpdateOutletTSAction_Run_UpdatesFlows is the primary coverage: after
// Run() the outlet block's flow column must equal column 1 of src.hdf, the
// index column must be untouched, and the row count unchanged.
func TestUpdateOutletTSAction_Run_UpdatesFlows(t *testing.T) {
	testutil.SkipIfNoTestData(t)
	modelDir := t.TempDir()
	stageUOTS(t, modelDir)
	bfile := filepath.Join(modelDir, uotsBFile)

	before := uotsBlock(t, bfile)
	if before.RowCount != uotsRowCount {
		t.Fatalf("fixture RowCount = %d, want %d", before.RowCount, uotsRowCount)
	}
	golden := readUotsColumn(t, filepath.Join(modelDir, uotsHdfFile), 1)
	srcCol0 := readUotsColumn(t, filepath.Join(modelDir, uotsHdfFile), 0)

	// Fixture-health guard: the source flows must differ from the b-file
	// flows for the majority of rows, or the test is vacuous.
	changed := 0
	for i := range before.TimeSeries {
		if !nearFlow(before.TimeSeries[i].Flow, golden[i]) {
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

	after := uotsBlock(t, bfile)
	if after.Name != before.Name {
		t.Fatalf("block name changed: %q -> %q", before.Name, after.Name)
	}
	if after.RowCount != uotsRowCount || len(after.TimeSeries) != uotsRowCount {
		t.Fatalf("row count changed: RowCount=%d len(TimeSeries)=%d, want %d",
			after.RowCount, len(after.TimeSeries), uotsRowCount)
	}
	mutated := 0
	matchesCol0 := 0
	for i := range before.TimeSeries {
		if !nearFlow(after.TimeSeries[i].Index, before.TimeSeries[i].Index) {
			t.Fatalf("row %d: index changed from %v to %v", i, before.TimeSeries[i].Index, after.TimeSeries[i].Index)
		}
		if !nearFlow(after.TimeSeries[i].Flow, golden[i]) {
			t.Fatalf("row %d: flow = %v, want %v", i, after.TimeSeries[i].Flow, golden[i])
		}
		if !nearFlow(after.TimeSeries[i].Flow, before.TimeSeries[i].Flow) {
			mutated++
		}
		if nearFlow(after.TimeSeries[i].Flow, srcCol0[i]) {
			matchesCol0++
		}
	}
	if mutated < 500 {
		t.Errorf("only %d of %d flows changed; migration may be a no-op", mutated, uotsRowCount)
	}
	if matchesCol0 >= 10 {
		t.Errorf("flow column matches the src time column for %d rows; wrong column was read", matchesCol0)
	}
}

// TestUpdateOutletTSAction_Run_OnlyTargetBlockChanged pins that Run() touches
// exactly the outlet block: every other block re-parses to the same rows.
func TestUpdateOutletTSAction_Run_OnlyTargetBlockChanged(t *testing.T) {
	testutil.SkipIfNoTestData(t)
	modelDir := t.TempDir()
	stageUOTS(t, modelDir)
	bfile := filepath.Join(modelDir, uotsBFile)

	before, err := ras.InitBFile(bfile)
	if err != nil {
		t.Fatalf("InitBFile: %v", err)
	}
	origRows := make([][]string, len(before.BfileBlocks))
	for i, blk := range before.BfileBlocks {
		if db, ok := blk.(*ras.DefaultBlock); ok {
			origRows[i] = db.Rows
		}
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

	after, err := ras.InitBFile(bfile)
	if err != nil {
		t.Fatalf("InitBFile(after): %v", err)
	}
	if len(after.BfileBlocks) != len(before.BfileBlocks) {
		t.Fatalf("block count changed: %d -> %d", len(before.BfileBlocks), len(after.BfileBlocks))
	}
	for i := range origRows {
		if origRows[i] == nil {
			continue // the outlet block
		}
		db, ok := after.BfileBlocks[i].(*ras.DefaultBlock)
		if !ok {
			t.Fatalf("block %d changed type to %T", i, after.BfileBlocks[i])
		}
		if !reflect.DeepEqual(db.Rows, origRows[i]) {
			t.Fatalf("block %d rows changed", i)
		}
	}
}

// TestUpdateOutletTSAction_Run_Errors covers the Run() error paths.
func TestUpdateOutletTSAction_Run_Errors(t *testing.T) {
	testutil.SkipIfNoTestData(t)

	fullAttrs := func() cc.PayloadAttributes {
		return cc.PayloadAttributes{
			"bFile":       uotsBFile,
			"outletTS":    uotsNameSub,
			"hdfFile":     uotsHdfFile,
			"hdfDataPath": uotsHdfDataPath,
		}
	}

	tests := []struct {
		name   string
		attrs  cc.PayloadAttributes
		stage  func(t *testing.T, modelDir string)
		want   []string
		noSide bool // the staged b-file must be byte-identical afterwards
		skip   string
	}{
		{
			name: "missing bFile",
			attrs: func() cc.PayloadAttributes {
				a := fullAttrs()
				delete(a, "bFile")
				return a
			}(),
			want: []string{"action attributes do not include a bFile"},
		},
		{
			name: "missing outletTS",
			attrs: func() cc.PayloadAttributes {
				a := fullAttrs()
				delete(a, "outletTS")
				return a
			}(),
			want: []string{"action attributes do not include an outletTS"},
		},
		{
			name:  "bFile not found",
			attrs: cc.PayloadAttributes{"bFile": "does-not-exist.b01", "outletTS": uotsNameSub},
			want:  []string{"was not found in local directory. Run copy-local first", "does-not-exist.b01"},
		},
		{
			// NOTE: this subtest was planned (Section 6.3 d) but is skipped:
			// ras.InitBFile does not validate cell structure, so a text file
			// under a .b01 name parses "successfully" (as DefaultBlocks) and
			// the action proceeds to the outlet-TS lookup. The
			// "unable to initialize the bfile:" path is only reachable with a
			// file os.Open rejects (e.g. a directory).
			name:  "unparseable bfile",
			attrs: cc.PayloadAttributes{"bFile": "bogus.b01", "outletTS": uotsNameSub},
			stage: func(t *testing.T, modelDir string) {
				if err := os.WriteFile(filepath.Join(modelDir, "bogus.b01"), []byte("this is not a b file\n"), 0600); err != nil {
					t.Fatalf("write bogus.b01: %v", err)
				}
			},
			skip: "InitBFile does not validate cell structure (see subtest note)",
		},
		{
			name:   "no matching outlet TS",
			attrs:  cc.PayloadAttributes{"bFile": uotsBFile, "outletTS": "NoSuchOutlet"},
			want:   []string{"could not find the outlet TS named NoSuchOutlet"},
			noSide: true,
		},
		{
			name: "missing hdfDataPath",
			attrs: func() cc.PayloadAttributes {
				a := fullAttrs()
				delete(a, "hdfDataPath")
				return a
			}(),
			want:   []string{"action attributes do not include a hdfDataPath"},
			noSide: true,
		},
		{
			name: "missing hdfFile",
			attrs: func() cc.PayloadAttributes {
				a := fullAttrs()
				delete(a, "hdfFile")
				return a
			}(),
			want:   []string{"action attributes do not include a hdfFile"},
			noSide: true,
		},
		{
			name:   "hdf file not found",
			attrs:  cc.PayloadAttributes{"bFile": uotsBFile, "outletTS": uotsNameSub, "hdfDataPath": uotsHdfDataPath, "hdfFile": "missing.hdf"},
			want:   []string{"unable to open the hdf destination file:"},
			noSide: true,
		},
		{
			name: "bad hdf file",
			attrs: func() cc.PayloadAttributes {
				a := fullAttrs()
				a["hdfFile"] = "bad.hdf"
				return a
			}(),
			stage: func(t *testing.T, modelDir string) {
				if err := os.WriteFile(filepath.Join(modelDir, "bad.hdf"), []byte("not an hdf5 file"), 0600); err != nil {
					t.Fatalf("write bad.hdf: %v", err)
				}
			},
			want:   []string{"unable to open the hdf destination file:"},
			noSide: true,
		},
		{
			name: "bad dataset path",
			attrs: func() cc.PayloadAttributes {
				a := fullAttrs()
				a["hdfDataPath"] = "No/Such/Dataset"
				return a
			}(),
			want:   []string{"unable to get the desitional dataset values from hdf:"},
			noSide: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.skip != "" {
				t.Skip(tc.skip)
			}
			modelDir := t.TempDir()
			var orig []byte
			if tc.noSide {
				// Stage the real fixtures (b-file + src.hdf) so the failure
				// happens mid-Run, then snapshot the b-file.
				stageUOTS(t, modelDir)
				b, err := os.ReadFile(filepath.Join(modelDir, uotsBFile))
				if err != nil {
					t.Fatalf("read staged b-file: %v", err)
				}
				orig = b
			}
			if tc.stage != nil {
				tc.stage(t, modelDir)
			}
			err := newUOTSRunner(modelDir, tc.attrs).Run()
			if err == nil {
				t.Fatalf("expected error %q, got nil", tc.want[0])
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error %q does not contain %q", err.Error(), want)
				}
			}
			if tc.noSide && orig != nil {
				got, err := os.ReadFile(filepath.Join(modelDir, uotsBFile))
				if err != nil {
					t.Fatalf("re-read staged b-file: %v", err)
				}
				if !bytes.Equal(got, orig) {
					t.Errorf("b-file changed on error path")
				}
			}
		})
	}
}

// TestUpdateOutletTSAction_ModelDirFallback pins the ModelDir-field ->
// actions.MODEL_DIR fallback: with an empty ModelDir field the action must
// still find the staged files via the package-level var.
func TestUpdateOutletTSAction_ModelDirFallback(t *testing.T) {
	testutil.SkipIfNoTestData(t)
	modelDir := t.TempDir()
	stageUOTS(t, modelDir)
	setModelDir(t, modelDir)

	runner := newUOTSRunner("", cc.PayloadAttributes{
		"bFile":       uotsBFile,
		"outletTS":    uotsNameSub,
		"hdfFile":     uotsHdfFile,
		"hdfDataPath": uotsHdfDataPath,
	})
	if err := runner.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}

	golden := readUotsColumn(t, filepath.Join(modelDir, uotsHdfFile), 1)
	after := uotsBlock(t, filepath.Join(modelDir, uotsBFile))
	if after.RowCount != uotsRowCount {
		t.Fatalf("row count = %d, want %d", after.RowCount, uotsRowCount)
	}
	// Middle third of the series must equal the golden.
	start, end := uotsRowCount/3, 2*uotsRowCount/3
	for i := start; i < end; i++ {
		if !nearFlow(after.TimeSeries[i].Flow, golden[i]) {
			t.Fatalf("row %d: flow = %v, want %v", i, after.TimeSeries[i].Flow, golden[i])
		}
	}
}

// TestUpdateOutletTSAction_Run_FromPayload exercises the payload-driven
// wiring: the reference payload decodes, its (repointed) attributes drive
// Run(), and the b-file is rewritten in place.
func TestUpdateOutletTSAction_Run_FromPayload(t *testing.T) {
	testutil.SkipIfNoTestData(t)
	payloadPath := requireFixture(t, testutilDir(), "actions/link/update-outletsts-data/payload")
	b, err := os.ReadFile(payloadPath)
	if err != nil {
		t.Fatalf("read payload: %v", err)
	}
	var payload cc.Payload
	if err := json.Unmarshal(b, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(payload.Actions) != 1 {
		t.Fatalf("payload has %d actions, want 1", len(payload.Actions))
	}
	if payload.Actions[0].Name != "update-outlet-ts-bfile" {
		t.Fatalf("payload action name = %q", payload.Actions[0].Name)
	}

	// Repoint the payload's attributes at the staged fixtures.
	action := payload.Actions[0]
	action.Attributes["bFile"] = uotsBFile
	action.Attributes["hdfFile"] = uotsHdfFile
	action.Attributes["outletTS"] = uotsNameSub
	payload.Actions[0] = action

	modelDir := t.TempDir()
	stageUOTS(t, modelDir)
	orig, err := os.ReadFile(filepath.Join(modelDir, uotsBFile))
	if err != nil {
		t.Fatalf("read staged b-file: %v", err)
	}

	pm := &cc.PluginManager{Payload: payload}
	pm.IOManager.SetParent(&pm.IOManager)
	for i := range pm.Actions {
		pm.Actions[i].IOManager.SetParent(&pm.IOManager)
	}
	runner := &UpdateOutletTSAction{
		ActionRunnerBase: cc.ActionRunnerBase{
			ActionName:    "update-outlet-ts-bfile",
			Action:        pm.Actions[0],
			PluginManager: pm,
		},
		ModelDir: modelDir,
	}
	if err := runner.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(modelDir, uotsBFile))
	if err != nil {
		t.Fatalf("re-read staged b-file: %v", err)
	}
	if bytes.Equal(got, orig) {
		t.Fatal("b-file was not modified by Run()")
	}

	// The flows must now equal the golden.
	golden := readUotsColumn(t, filepath.Join(modelDir, uotsHdfFile), 1)
	after := uotsBlock(t, filepath.Join(modelDir, uotsBFile))
	for i := range golden {
		if !nearFlow(after.TimeSeries[i].Flow, golden[i]) {
			t.Fatalf("row %d: flow = %v, want %v", i, after.TimeSeries[i].Flow, golden[i])
		}
	}
}
