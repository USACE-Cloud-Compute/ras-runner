package actions

import (
	"encoding/json"
	"math"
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

// h5toH5DataPath is the 2-D float32 dataset path in src.hdf (verified with
// h5ls: {841, 6}). The fixture's payload already points at this path for both
// the src and dest data sources, so the same path is used for both.
const h5toH5DataPath = "Results/Unsteady/Output/Output Blocks/DSS Hydrograph Output/" +
	"Unsteady Time Series/2D Flow Areas/ray-roberts/Reference Lines/Flow"

// readFullDataset reads the entire 2-D float32 dataset at datapath from path.
// Returns the row-major data plus the shape.
func readFullDataset(t *testing.T, path, datapath string) ([]float32, int, int) {
	t.Helper()
	f, err := hdf5.OpenFile(path, hdf5.F_ACC_RDONLY)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	ds, err := util.NewHdfDataset(datapath, util.HdfReadOptions{
		Dtype: reflect.Float32, File: f, ReadOnCreate: true,
	})
	if err != nil {
		t.Fatalf("open dataset %s: %v", datapath, err)
	}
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

// buildEmptyHdf creates a fresh, empty HDF5 file at path containing a single
// rows x cols float32 dataset at dataPath, zero-filled. This models a real RAS
// destination: a file with the dataset skeleton but no populated data.
func buildEmptyHdf(t *testing.T, path, dataPath string, rows, cols int) {
	t.Helper()
	data := make([]float32, rows*cols)
	buildSyntheticHdf(t, path, dataPath, rows, cols, data)
}

// buildSyntheticHdf writes a minimal HDF5 file at path containing a single
// rows x cols float32 dataset at dataPath holding the row-major data.
func buildSyntheticHdf(t *testing.T, path, dataPath string, rows, cols int, data []float32) string {
	t.Helper()
	f, err := hdf5.CreateFile(path, hdf5.F_ACC_TRUNC)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	defer f.Close()
	// Create nested groups for the dataset path, one level at a time.
	if parts := strings.Split(dataPath, "/"); len(parts) > 1 {
		cur := ""
		for _, part := range parts[:len(parts)-1] {
			cur = cur + "/" + part
			if _, err := f.CreateGroup(cur); err != nil {
				t.Fatalf("CreateGroup(%s): %v", cur, err)
			}
		}
	}
	dspace, err := hdf5.CreateSimpleDataspace([]uint{uint(rows), uint(cols)}, []uint{uint(rows), uint(cols)})
	if err != nil {
		t.Fatalf("CreateSimpleDataspace: %v", err)
	}
	ds, err := f.CreateDataset(dataPath, hdf5.T_NATIVE_FLOAT, dspace)
	if err != nil {
		t.Fatalf("CreateDataset: %v", err)
	}
	if err := ds.Write(&data); err != nil {
		t.Fatalf("Write: %v", err)
	}
	ds.Close()
	dspace.Close()
	return path
}

// loadH5Payload decodes the hdf-to-hdf payload fixture from disk. No CcStore,
// no InitPluginManager, no CC_* env — the payload is a plain file.
func loadH5Payload(t *testing.T) cc.Payload {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h5toH5Dir, "payload-hdf5-to-hdf5"))
	if err != nil {
		t.Fatalf("read payload: %v", err)
	}
	var payload cc.Payload
	if err := json.Unmarshal(b, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return payload
}

// newH5Runner builds the HdftoHdfDatasetAction from the payload the way
// production wires the PluginManager (but without a CcStore / CC_* env).
func newH5Runner(t *testing.T, payload *cc.Payload) *HdftoHdfDatasetAction {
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
	return &HdftoHdfDatasetAction{
		ActionRunnerBase: cc.ActionRunnerBase{
			ActionName:    "hdf-to-hdf",
			Action:        pm.Actions[0],
			PluginManager: pm,
		},
	}
}

// TestCopyHdf5Dataset_Success is the primary coverage: the dest dataset must
// equal the source dataset after the copy, and the sentinel written into
// dest[0][0] must have been overwritten.
func TestCopyHdf5Dataset_Success(t *testing.T) {
	srcPath := requireFixture(t, h5toH5Dir, "src.hdf")
	tmpDir := t.TempDir()
	absSrc := filepath.Join(tmpDir, "src.hdf")
	absDest := filepath.Join(tmpDir, "dest.hdf")
	copyFile(t, srcPath, absSrc)

	// Golden: read the source dataset (also gives its shape).
	golden, srcRows, srcCols := readFullDataset(t, absSrc, h5toH5DataPath)

	// dest is a fresh, empty HDF5 file with the same dataset shape but no data
	// (models a real RAS destination, not a copy of the populated source).
	buildEmptyHdf(t, absDest, h5toH5DataPath, srcRows, srcCols)

	if err := CopyHdf5Dataset(absSrc, h5toH5DataPath, absDest, h5toH5DataPath); err != nil {
		t.Fatalf("CopyHdf5Dataset: %v", err)
	}

	// Verify: dest dataset == golden (all cells).
	after, _, _ := readFullDataset(t, absDest, h5toH5DataPath)
	if len(after) != len(golden) {
		t.Fatalf("cell count changed: before=%d after=%d", len(golden), len(after))
	}
	for i := range golden {
		if !near32(after[i], golden[i]) {
			t.Fatalf("cell %d: got %v want %v", i, after[i], golden[i])
		}
	}
	// dest started as an empty (zero-filled) file, so if the copy was a no-op
	// the first cell would still be 0 rather than the source value.
	if after[0] == 0 {
		t.Fatalf("dest[0][0] is still 0; the copy was a no-op")
	}
}

// TestCopyHdf5Dataset_ColMismatch: src and dest with different column counts.
func TestCopyHdf5Dataset_ColMismatch(t *testing.T) {
	tmpDir := t.TempDir()
	srcData := make([]float32, 4*3)
	destData := make([]float32, 4*5)
	for i := range srcData {
		srcData[i] = float32(i)
	}
	for i := range destData {
		destData[i] = float32(i)
	}
	srcPath := buildSyntheticHdf(t, filepath.Join(tmpDir, "src.hdf"), h5toH5DataPath, 4, 3, srcData)
	destPath := buildSyntheticHdf(t, filepath.Join(tmpDir, "dest.hdf"), h5toH5DataPath, 4, 5, destData)

	err := CopyHdf5Dataset(srcPath, h5toH5DataPath, destPath, h5toH5DataPath)
	if err == nil {
		t.Fatal("expected column mismatch error, got nil")
	}
	want := "source column count doesnt equal dest column count"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
	}
}

// TestCopyHdf5Dataset_RowMismatch: src and dest with different row counts.
func TestCopyHdf5Dataset_RowMismatch(t *testing.T) {
	tmpDir := t.TempDir()
	srcData := make([]float32, 4*3)
	destData := make([]float32, 6*3)
	for i := range srcData {
		srcData[i] = float32(i)
	}
	for i := range destData {
		destData[i] = float32(i)
	}
	srcPath := buildSyntheticHdf(t, filepath.Join(tmpDir, "src.hdf"), h5toH5DataPath, 4, 3, srcData)
	destPath := buildSyntheticHdf(t, filepath.Join(tmpDir, "dest.hdf"), h5toH5DataPath, 6, 3, destData)

	err := CopyHdf5Dataset(srcPath, h5toH5DataPath, destPath, h5toH5DataPath)
	if err == nil {
		t.Fatal("expected row mismatch error, got nil")
	}
	want := "source row count doesnt equal dest row count"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
	}
}

// TestCopyHdf5Dataset_SrcNotExists: a missing source file is an error.
func TestCopyHdf5Dataset_SrcNotExists(t *testing.T) {
	tmpDir := t.TempDir()
	destData := make([]float32, 4*3)
	destPath := buildSyntheticHdf(t, filepath.Join(tmpDir, "dest.hdf"), h5toH5DataPath, 4, 3, destData)

	err := CopyHdf5Dataset(filepath.Join(tmpDir, "nonexistent.hdf"), h5toH5DataPath, destPath, h5toH5DataPath)
	if err == nil {
		t.Fatal("expected error for missing src, got nil")
	}
}

// TestCopyHdf5Dataset_DestNotExists: a missing dest file is an error.
func TestCopyHdf5Dataset_DestNotExists(t *testing.T) {
	srcPath := requireFixture(t, h5toH5Dir, "src.hdf")
	tmpDir := t.TempDir()

	err := CopyHdf5Dataset(srcPath, h5toH5DataPath, filepath.Join(tmpDir, "nonexistent.hdf"), h5toH5DataPath)
	if err == nil {
		t.Fatal("expected error for missing dest, got nil")
	}
}

// TestHdfToHdfRun_Adapter exercises the thin Run() adapter: it wires the
// cc-go-sdk PluginManager from the on-disk payload, stages the files, calls
// Run(), and asserts Run() returns nil and the dest file was modified. It
// deliberately does NOT assert on the copied values — that is
// CopyHdf5Dataset's job, already covered above.
func TestHdfToHdfRun_Adapter(t *testing.T) {
	payload := loadH5Payload(t)
	tmpDir := t.TempDir()
	absSrc := filepath.Join(tmpDir, "src.hdf")
	absDest := filepath.Join(tmpDir, "dest.hdf")
	srcPath := requireFixture(t, h5toH5Dir, "src.hdf")
	copyFile(t, srcPath, absSrc)
	// dest is a fresh, empty HDF5 file (not a copy of the populated source).
	// Shape is taken from the source so the copy's dimension check passes.
	_, srcRows, srcCols := readFullDataset(t, absSrc, h5toH5DataPath)
	buildEmptyHdf(t, absDest, h5toH5DataPath, srcRows, srcCols)

	// Run() and CopyHdf5Dataset read Paths["hdf"] raw (no store-root
	// prepending), so the paths must be absolute. In this payload the input
	// and output data sources live at the action level.
	payload.Actions[0].Inputs[0].Paths["hdf"] = absSrc
	payload.Actions[0].Outputs[0].Paths["hdf"] = absDest

	runner := newH5Runner(t, &payload)

	before, err := os.Stat(absDest)
	if err != nil {
		t.Fatalf("stat dest before: %v", err)
	}
	if err := runner.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	after, err := os.Stat(absDest)
	if err != nil {
		t.Fatalf("stat dest after: %v", err)
	}
	if before.ModTime().Equal(after.ModTime()) && before.Size() == after.Size() {
		t.Error("dest file was not modified by Run()")
	}
}

// TestHdfToHdfRun_DataSourceErrors covers the Run() data-source resolution
// error paths, which need no HDF5 data.
func TestHdfToHdfRun_DataSourceErrors(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(p *cc.Payload)
		want   string
	}{
		{
			name: "missing src",
			mutate: func(p *cc.Payload) {
				// Drop the "src" input from the action-level Inputs (where it lives
				// in this payload). With no action input and no parent input,
				// GetInputDataSource("src") fails.
				p.Actions[0].Inputs = nil
			},
			want: "missing input datasource named src",
		},
		{
			name: "missing dest",
			mutate: func(p *cc.Payload) {
				// Drop the "dest" output from the action-level Outputs.
				p.Actions[0].Outputs = nil
			},
			want: "missing output source named dest",
		},
		{
			name: "datapath length mismatch",
			mutate: func(p *cc.Payload) {
				// In this payload the inputs/outputs live at the action level.
				// Make the src data source have 2 data paths and dest 1.
				src := p.Actions[0].Inputs[0]
				src.DataPaths = map[string]string{"a": "x", "b": "y"}
				p.Actions[0].Inputs[0] = src
				dest := p.Actions[0].Outputs[0]
				dest.DataPaths = map[string]string{"a": "x"}
				p.Actions[0].Outputs[0] = dest
			},
			want: "src and dest datapath lengths do not match",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			payload := loadH5Payload(t)
			tc.mutate(&payload)
			runner := newH5Runner(t, &payload)
			err := runner.Run()
			if err == nil {
				t.Fatalf("expected error %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}

// near32 reports whether a and b are equal within a 1e-6 relative tolerance
// (exact match for equal values).
func near32(a, b float32) bool {
	if a == b {
		return true
	}
	if a == 0 {
		return b == 0
	}
	return math.Abs(float64(a-b)/float64(a)) < 1e-6
}
