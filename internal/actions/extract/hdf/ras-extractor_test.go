package hdf

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"ras-runner/internal/actions"
	"ras-runner/internal/testutil"

	cc "github.com/usace-cloud-compute/cc-go-sdk"
)

const (
	// srcHdfFixture is a slimmed-down extract of the full Duwamish results
	// file, containing only the datasets and attributes exercised by these
	// tests.
	srcHdfFixture = "src.hdf"

	tsBase       = "/Results/Unsteady/Output/Output Blocks/Base Output/Unsteady Time Series"
	bcGroup      = tsBase + "/Boundary Conditions"
	summaryGroup = "/Results/Unsteady/Summary"

	// payloadPath is the cc.Payload fixture for the ras-extract action,
	// repo-relative to this package dir (actions/extract/hdf).
	payloadPath = "../../../testData/actions/extract/ras-extract/payload"
)

// duwamishPath returns the fixture path to the Duwamish results extract and
// skips the test if the fixture is not present.
func duwamishPath(t *testing.T) string {
	t.Helper()
	testutil.SkipIfNoFile(t, srcHdfFixture)
	return testutil.FixturePath(t, srcHdfFixture)
}

// resetAccumulator clears the package-level writer accumulator so tests do not
// observe state leaked from other tests (Change C in the testing plan).
func resetAccumulator(t *testing.T) {
	t.Helper()
	writerAccumulator.Reset()
	t.Cleanup(func() { writerAccumulator.Reset() })
}

// accumulatorJson marshals the writer accumulator to JSON for shape assertions.
func accumulatorJson(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(&writerAccumulator)
	if err != nil {
		t.Fatalf("failed to marshal writer accumulator: %v", err)
	}
	return string(b)
}

// blockFor pulls the RasExtractorOutputBlock[T] out of the accumulator block
// named blockName, keyed by datasetName. It fails the test if either is absent
// or the stored value is not the expected block type.
func blockFor[T RasExtractDataTypes](t *testing.T, blockName, datasetName string) RasExtractorOutputBlock[T] {
	t.Helper()
	entries := writerAccumulator.Data[blockName]
	if len(entries) == 0 {
		t.Fatalf("no entries in accumulator block %q", blockName)
	}
	for _, entry := range entries {
		if v, ok := entry[datasetName]; ok {
			block, ok := v.(RasExtractorOutputBlock[T])
			if !ok {
				t.Fatalf("expected RasExtractorOutputBlock[%s] for %s, got %T",
					reflect.TypeOf(zeroValue[T]()).Kind(), datasetName, v)
			}
			return block
		}
	}
	t.Fatalf("dataset %q not found in accumulator block %q", datasetName, blockName)
	return RasExtractorOutputBlock[T]{}
}

// zeroValue returns the zero value of T, used only to report its kind in errors.
func zeroValue[T any]() T { var z T; return z }

// floatClose is a small float equality helper (absolute tolerance).
func floatClose(t *testing.T, got, want float64, tol float64, label string) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %v, want %v (±%v)", label, got, want, tol)
	}
}

// =============================================================================
// DataExtract — group mode
// =============================================================================

// TestDatasetExtractGroupFloat32 exercises the generic DataExtract over an
// HDF5 group of float32 boundary condition datasets.
func TestDatasetExtractGroupFloat32(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := RasExtractInput{
		GroupPath:      bcGroup,
		Colnames:       []string{"stage", "flow"},
		ExcludePattern: "Flow per Face|Stage per Face|Flow per Cell",
		DataType:       reflect.Float32,
		WriterType:     ConsoleWriter,
	}

	if err := DataExtract[float32](input, fpath); err != nil {
		t.Fatalf("DataExtract returned error: %v", err)
	}
}

// TestDatasetExtractGroupWithPostprocess asserts that a group extraction with
// Postprocess ["max"] produces a per-column summary for every extracted
// dataset, that the exclude pattern keeps out the per-face/per-cell datasets,
// that the accumulator key is the dataset base name while block.Dataset is the
// full path, and that the summary value is the true per-column max (a
// non-tautology check against an independently computed golden).
func TestDatasetExtractGroupWithPostprocess(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := RasExtractInput{
		GroupPath:      bcGroup,
		Colnames:       []string{"stage", "flow"},
		Postprocess:    []string{"max"},
		ExcludePattern: "Flow per Face|Stage per Face|Flow per Cell",
		DataType:       reflect.Float32,
		WriteSummary:   true,
		WriterType:     JsonWriter,
		WriteBlockName: "bcline_peak",
	}

	if err := DataExtract[float32](input, fpath); err != nil {
		t.Fatalf("DataExtract returned error: %v", err)
	}

	if len(writerAccumulator.Data["bcline_peak"]) == 0 {
		t.Fatal("expected at least one extracted dataset in accumulator block 'bcline_peak'")
	}
	excl := regexp.MustCompile(`Flow per Face|Stage per Face|Flow per Cell`)
	sawGRN10 := false
	for _, entry := range writerAccumulator.Data["bcline_peak"] {
		for dsname, v := range entry {
			if excl.MatchString(dsname) {
				t.Errorf("excluded dataset %q was extracted", dsname)
			}
			block, ok := v.(RasExtractorOutputBlock[float32])
			if !ok {
				t.Fatalf("expected RasExtractorOutputBlock[float32] for %s, got %T", dsname, v)
			}
			if block.Dataset != bcGroup+"/"+dsname {
				t.Errorf("dataset path = %q, want %q", block.Dataset, bcGroup+"/"+dsname)
			}
			maxs, ok := block.Summaries["max"]
			if !ok {
				t.Errorf("dataset %s: expected max summary, got none", dsname)
				continue
			}
			// Golden: S_GRN10 is a 2-column series (stage, flow) with known
			// per-column maxima. A wrong-column or zero-filled summary fails.
			if dsname == "S_GRN10" {
				sawGRN10 = true
				if len(maxs) != 2 {
					t.Fatalf("S_GRN10 max summary has %d values, want 2", len(maxs))
				}
				floatClose(t, toFloat(t, maxs[0]), 9.0240, 1e-3, "S_GRN10 max[0]")
				floatClose(t, toFloat(t, maxs[1]), 116.625, 1e-3, "S_GRN10 max[1]")
			}
		}
	}
	if !sawGRN10 {
		t.Fatal("expected S_GRN10 to be extracted (golden check not run)")
	}
}

// TestDatasetExtractGroupMatchPattern asserts MatchPattern selects only the
// matching dataset within the group.
func TestDatasetExtractGroupMatchPattern(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := RasExtractInput{
		GroupPath:      bcGroup,
		MatchPattern:   `^S_GRN10$`,
		DataType:       reflect.Float32,
		WriteData:      true,
		WriterType:     JsonWriter,
		WriteBlockName: "match",
	}

	if err := DataExtract[float32](input, fpath); err != nil {
		t.Fatalf("DataExtract returned error: %v", err)
	}

	entries := writerAccumulator.Data["match"]
	if len(entries) != 1 {
		t.Fatalf("expected exactly 1 extracted dataset, got %d", len(entries))
	}
	if _, ok := entries[0]["S_GRN10"]; !ok {
		t.Fatalf("expected S_GRN10 to be the sole extracted dataset, got keys %v", keys(entries[0]))
	}
}

// TestDatasetExtract_MissingGroup asserts a bad group path returns the wrapped
// "unable to read hdf5 group objects" error.
func TestDatasetExtract_MissingGroup(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := RasExtractInput{
		GroupPath:  "/no/such/group",
		DataType:   reflect.Float32,
		WriterType: JsonWriter,
	}

	err := DataExtract[float32](input, fpath)
	if err == nil {
		t.Fatal("expected an error for a missing group, got nil")
	}
	if !strings.Contains(err.Error(), "unable to read hdf5 group objects") {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), "unable to read hdf5 group objects")
	}
}

// =============================================================================
// DataExtract — single-dataset mode
// =============================================================================

// TestDatasetExtractSingleFloat64 exercises a dataset (not group) extraction
// with the float64 Time dataset, asserting the decoded rows/rows-endpoints.
func TestDatasetExtractSingleFloat64(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := RasExtractInput{
		DataPath:       tsBase + "/Time",
		DataType:       reflect.Float64,
		WriteData:      true,
		WriterType:     JsonWriter,
		WriteBlockName: "time",
	}

	if err := DataExtract[float64](input, fpath); err != nil {
		t.Fatalf("DataExtract returned error: %v", err)
	}

	block := blockFor[float64](t, "time", "Time")
	if block.Dataset != tsBase+"/Time" {
		t.Errorf("Dataset = %q, want %q", block.Dataset, tsBase+"/Time")
	}
	if len(block.Data) != 1441 {
		t.Fatalf("Time has %d rows, want 1441", len(block.Data))
	}
	floatClose(t, float64(block.Data[0][0]), 0, 1e-9, "Time[0]")
	floatClose(t, float64(block.Data[1440][0]), 15, 1e-6, "Time[last]")
}

// TestDatasetExtractSingleInt32 exercises int32 extraction against the
// Cell Indexes dataset, asserting the exact first row (verified with h5dump:
// 1, 2, 37, 38, …).
func TestDatasetExtractSingleInt32(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := RasExtractInput{
		DataPath:       "Event Conditions/Meteorology/Precipitation/2D Flow Areas/Perimeter 1/Cell Indexes",
		DataType:       reflect.Int32,
		WriteData:      true,
		WriterType:     JsonWriter,
		WriteBlockName: "int32",
	}

	if err := DataExtract[int32](input, fpath); err != nil {
		t.Fatalf("DataExtract returned error: %v", err)
	}

	block := blockFor[int32](t, "int32", "Cell Indexes")
	if len(block.Data) != 89948 {
		t.Fatalf("Cell Indexes has %d rows, want 89948", len(block.Data))
	}
	want := []int32{1, 2, 37, 38}
	got := block.Data[0][:4]
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Cell Indexes row0[:4] = %v, want %v", got, want)
		}
	}
}

// NOTE — string dataset extraction is intentionally NOT tested here.
// DataExtract[string] (util.NewHdfDataset with a string dtype) triggers a cgo
// runtime fatal ("gcDrainN phase incorrect" / "cgoUse should not be called")
// in the pinned go-hdf5 binding, which aborts the whole test binary. This is a
// production/binding bug, not a test bug; the string *attribute* path
// (AttributeExtract) is exercised and stable. Re-add a string-dataset test once
// the binding is fixed.

// TestDatasetExtract_MissingDataset asserts a bad dataset path is collected
// into the extractErrors container (it does not abort the loop) and that the
// container reports the canonical message.
func TestDatasetExtract_MissingDataset(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := RasExtractInput{
		DataPath:   "/no/such/dataset",
		DataType:   reflect.Float64,
		WriterType: JsonWriter,
	}

	err := DataExtract[float64](input, fpath)
	if err == nil {
		t.Fatal("expected an error for a missing dataset, got nil")
	}
	var ee *extractErrors
	if !errors.As(err, &ee) {
		t.Fatalf("expected *extractErrors, got %T (%v)", err, err)
	}
	if ee.Error() != "one or more errors occurred during extraction" {
		t.Errorf("Error() = %q, want the canonical message", ee.Error())
	}
	if len(ee.Unwrap()) == 0 {
		t.Error("expected at least one underlying per-dataset error")
	}
}

// =============================================================================
// RunExtract — writer guard
// =============================================================================

// TestRunExtract_InvalidWriterType asserts an unwired writer type (csv) yields
// the "invalid writer type" error. The dataset must exist (the read happens
// before the writer is chosen), so a real path is used.
func TestRunExtract_InvalidWriterType(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	x, err := NewRasExtractor[float32](fpath)
	if err != nil {
		t.Fatalf("NewRasExtractor: %v", err)
	}
	defer x.Close()

	err = x.RunExtract(RasExtractInput{
		DataPath:   tsBase + "/Time",
		WriterType: "csv",
	})
	if err == nil {
		t.Fatal("expected an error for an invalid writer type, got nil")
	}
	if !strings.Contains(err.Error(), "invalid writer type: csv") {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), "invalid writer type: csv")
	}
}

// =============================================================================
// AttributeExtract
// =============================================================================

// TestAttributeExtractRootGroup asserts attribute extraction on the root group
// returns the exact string values.
func TestAttributeExtractRootGroup(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := AttributeExtractInput{
		AttributePath:  "/",
		AttributeNames: []string{"File Type", "File Version"},
		WriteBlockName: "file-attrs",
	}

	if err := AttributeExtract(input, fpath); err != nil {
		t.Fatalf("AttributeExtract returned error: %v", err)
	}

	block := blockFor[float32](t, "file-attrs", "attributes")
	if block.Dataset != "/" {
		t.Errorf("Dataset = %q, want %q", block.Dataset, "/")
	}
	if v := block.Record["File Version"]; v != "HEC-RAS 6.6 September 2024" {
		t.Errorf("File Version = %v, want %q", v, "HEC-RAS 6.6 September 2024")
	}
	if v := block.Record["File Type"]; v != "HEC-RAS Results" {
		t.Errorf("File Type = %v, want %q", v, "HEC-RAS Results")
	}
}

// TestAttributeExtractSummaryGroup asserts attribute extraction on the summary
// group decodes a string, an int32, and a NaN float (stored as nil).
func TestAttributeExtractSummaryGroup(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := AttributeExtractInput{
		AttributePath:  summaryGroup,
		AttributeNames: []string{"Solution", "Maximum number of cores", "Time Solution Went Unstable"},
		WriteBlockName: "summary-attrs",
	}

	if err := AttributeExtract(input, fpath); err != nil {
		t.Fatalf("AttributeExtract returned error: %v", err)
	}

	block := blockFor[float32](t, "summary-attrs", "attributes")
	if v := block.Record["Solution"]; v != "Unsteady Finished Successfully" {
		t.Errorf("Solution = %v, want %q", v, "Unsteady Finished Successfully")
	}
	if v, ok := block.Record["Maximum number of cores"].(int); !ok || v != 4 {
		t.Errorf("Maximum number of cores = %v (%T), want int 4", block.Record["Maximum number of cores"], block.Record["Maximum number of cores"])
	}
	if v, ok := block.Record["Time Solution Went Unstable"]; ok && v != nil {
		t.Errorf("Time Solution Went Unstable = %v, want nil (NaN)", v)
	}
}

// TestAttributeExtract_MissingName asserts a non-existent attribute name is
// silently skipped (no error, absent from the record) while a present one is
// read.
func TestAttributeExtract_MissingName(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := AttributeExtractInput{
		AttributePath:  summaryGroup,
		AttributeNames: []string{"Solution", "No Such Attribute"},
		WriteBlockName: "missing-name",
	}

	if err := AttributeExtract(input, fpath); err != nil {
		t.Fatalf("AttributeExtract returned error: %v", err)
	}

	block := blockFor[float32](t, "missing-name", "attributes")
	if _, ok := block.Record["Solution"]; !ok {
		t.Error("expected Solution in record")
	}
	if _, ok := block.Record["No Such Attribute"]; ok {
		t.Error("did not expect 'No Such Attribute' in record")
	}
}

// TestAttributeExtract_MissingGroup asserts a bad attribute path returns the
// OpenGroup error.
func TestAttributeExtract_MissingGroup(t *testing.T) {
	resetAccumulator(t)
	fpath := duwamishPath(t)

	input := AttributeExtractInput{
		AttributePath:  "/no/such",
		AttributeNames: []string{"Solution"},
		WriteBlockName: "missing-group",
	}

	if err := AttributeExtract(input, fpath); err == nil {
		t.Fatal("expected an error for a missing group, got nil")
	}
}

// =============================================================================
// Unexported helpers (pure logic)
// =============================================================================

func TestFlattenArray(t *testing.T) {
	got := flattenArray([][]string{{"a", "x"}, {"b", "y"}}, 0)
	want := []string{"a", "b"}
	if len(got) != len(want) {
		t.Fatalf("flattenArray len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("flattenArray[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestColumnMaxMin(t *testing.T) {
	data := [][]float32{{1, 9}, {5, 2}, {3, 7}}
	if got := columnMax(data, 0); got != 5 {
		t.Errorf("columnMax col0 = %v, want 5", got)
	}
	if got := columnMin(data, 0); got != 1 {
		t.Errorf("columnMin col0 = %v, want 1", got)
	}
	if got := columnMax(data, 1); got != 9 {
		t.Errorf("columnMax col1 = %v, want 9", got)
	}
	if got := columnMin(data, 1); got != 2 {
		t.Errorf("columnMin col1 = %v, want 2", got)
	}
}

func TestIsValueNaN(t *testing.T) {
	if !isValueNaN(reflect.ValueOf(float32(math.NaN()))) {
		t.Error("isValueNaN(float32 NaN) = false, want true")
	}
	if isValueNaN(reflect.ValueOf(float64(1.0))) {
		t.Error("isValueNaN(float64 1.0) = true, want false")
	}
	if isValueNaN(reflect.ValueOf(int(3))) {
		t.Error("isValueNaN(int 3) = true, want false")
	}
}

// =============================================================================
// RasExtractAction.Run — adapter (wiring only)
// =============================================================================

// setModelDir points actions.MODEL_DIR at dir for the duration of the test and
// restores the original value on exit. MODEL_DIR is a package-level var that is
// read at call time (modelResultsPath := actions.MODEL_DIR + ...), so overriding
// the var directly is effective even though it is initialized at import time.
// (t.Setenv would NOT work — the var was already captured at init.)
func setModelDir(t *testing.T, dir string) {
	t.Helper()
	orig := actions.MODEL_DIR
	actions.MODEL_DIR = dir
	t.Cleanup(func() { actions.MODEL_DIR = orig })
}

// stageModelDir copies the fixture to <modelDir>/Duwamish_17110013.p01.tmp.hdf
// (the path the action builds from MODEL_DIR + modelPrefix + plan) and points
// actions.MODEL_DIR at the temp dir.
func stageModelDir(t *testing.T) {
	t.Helper()
	modelDir := t.TempDir()
	if err := copyFile(duwamishPath(t), filepath.Join(modelDir, "Duwamish_17110013.p01.tmp.hdf")); err != nil {
		t.Fatalf("failed to stage results file: %v", err)
	}
	setModelDir(t, modelDir)
}

// buildRunner loads the payload, re-points the FS store root at storeRoot and
// the action attributes at actionAttrs, connects the stores, and returns a
// *RasExtractAction wired for Run().
func buildRunner(t *testing.T, storeRoot string, actionAttrs map[string]any) *RasExtractAction {
	t.Helper()
	b, err := os.ReadFile(payloadPath)
	if err != nil {
		t.Fatalf("failed to read payload: %v", err)
	}
	var payload cc.Payload
	if err := json.Unmarshal(b, &payload); err != nil {
		t.Fatalf("failed to decode payload: %v", err)
	}
	if len(payload.Actions) == 0 {
		t.Fatal("payload has no actions")
	}
	for i := range payload.Stores {
		if payload.Stores[i].StoreType == "FS" {
			payload.Stores[i].Parameters["root"] = storeRoot
		}
	}
	payload.Actions[0].Attributes = actionAttrs

	// BlockFS.PutObject does not create parent directories for a reader
	// source; pre-create the output dir the payload's extract path lands in.
	if err := os.MkdirAll(filepath.Join(storeRoot, "extract"), 0o755); err != nil {
		t.Fatalf("failed to create store output dir: %v", err)
	}

	cc.RegisterStoreTypes()
	if err := cc.ConnectStores(&payload.Stores); err != nil {
		t.Fatalf("ConnectStores: %v", err)
	}

	pm := &cc.PluginManager{Payload: payload}
	pm.IOManager.SetParent(&pm.IOManager)
	for i := range pm.Actions {
		pm.Actions[i].IOManager.SetParent(&pm.IOManager)
	}
	return &RasExtractAction{ActionRunnerBase: cc.ActionRunnerBase{
		ActionName:    "ras-extract",
		Action:        pm.Actions[0],
		PluginManager: pm,
	}}
}

// TestRasExtractRun_PutToJsonStore exercises the full adapter: attribute
// parsing, MODEL_DIR file resolution, group extraction, the Put to the FS
// output store, and the post-Put accumulator reset. It asserts wiring
// concerns (file exists, top-level block key present, accumulator emptied),
// not per-dataset values.
//
// KNOWN DEFECT: the non-accumulate path calls a.Action.Put, which routes to
// filesapi.BlockFS.PutObject. That method panics (nil pointer in
// CopyWithContext) when the source is an io.Reader — it only handles
// Source.Data / Source.Filepath. The production code passes a *bytes.Reader,
// so this path panics with the pinned filesapi
// (v0.0.0-20261019130306-86cdead80864). This test is skipped (not failed) so
// the panic doesn't abort the whole test binary. Re-enable (remove the skip)
// once filesapi's BlockFS.PutObject is fixed to copy from Source.Reader.
func TestRasExtractRun_PutToJsonStore(t *testing.T) {
	//t.Skip("KNOWN DEFECT: filesapi.BlockFS.PutObject panics on a reader source; " +
	//	"see test comment. Re-enable once the SDK/filesapi Put path is fixed.")

	resetAccumulator(t)
	stageModelDir(t)
	storeRoot := t.TempDir()

	runner := buildRunner(t, storeRoot, map[string]any{
		"block-name":       "bcline_peak",
		"grouppath":        bcGroup,
		"exclude":          "Flow per Face|Stage per Face|Flow per Cell",
		"colnames":         []any{"stage", "flow"},
		"postprocess":      []any{"max"},
		"datatype":         "float32",
		"writesummary":     true,
		"outputformat":     "json",
		"outputDataSource": "extract",
	})

	if err := runner.Run(); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	out := filepath.Join(storeRoot, "extract", "boundary-condition-peak.json")
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("expected extracted JSON at %s: %v", out, err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatalf("extracted JSON is not an object: %v", err)
	}
	raw, ok := top["bcline_peak"]
	if !ok {
		t.Fatalf("expected top-level key 'bcline_peak' in extracted JSON, got keys %v", topKeys(top))
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil || len(arr) == 0 {
		t.Fatalf("expected a non-empty array for 'bcline_peak', got %s", raw)
	}

	if len(writerAccumulator.Data) != 0 {
		t.Errorf("expected accumulator to be reset after Put, but %d blocks remain", len(writerAccumulator.Data))
	}
}

// TestRasExtractRun_AccumulateOnly asserts that accumulate-results short-circuits
// the Put: no file is written and the accumulator retains the data.
func TestRasExtractRun_AccumulateOnly(t *testing.T) {
	resetAccumulator(t)
	stageModelDir(t)
	storeRoot := t.TempDir()

	runner := buildRunner(t, storeRoot, map[string]any{
		"block-name":         "bcline_peak",
		"grouppath":          bcGroup,
		"exclude":            "Flow per Face|Stage per Face|Flow per Cell",
		"colnames":           []any{"stage", "flow"},
		"postprocess":        []any{"max"},
		"datatype":           "float32",
		"writesummary":       true,
		"outputformat":       "json",
		"accumulate-results": true,
	})

	if err := runner.Run(); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(storeRoot, "extract", "boundary-condition-peak.json")); !os.IsNotExist(err) {
		t.Error("expected no file written in accumulate mode, but it exists")
	}
	if len(writerAccumulator.Data["bcline_peak"]) == 0 {
		t.Error("expected accumulator to retain 'bcline_peak' in accumulate mode")
	}
}

// TestRasExtractRun_InvalidDataType asserts an unknown datatype is rejected
// with the "invalid data type" error before any extraction or Put.
func TestRasExtractRun_InvalidDataType(t *testing.T) {
	resetAccumulator(t)
	stageModelDir(t)
	storeRoot := t.TempDir()

	runner := buildRunner(t, storeRoot, map[string]any{
		"datapath":     tsBase + "/Time",
		"datatype":     "float16",
		"outputformat": "console",
	})

	err := runner.Run()
	if err == nil {
		t.Fatal("expected an error for an invalid data type, got nil")
	}
	if !strings.Contains(err.Error(), "invalid data type: float16") {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), "invalid data type: float16")
	}
}

// TestRasExtractRun_MissingFile asserts that when the results file is not
// staged under MODEL_DIR, Run returns the HDF5 open error.
func TestRasExtractRun_MissingFile(t *testing.T) {
	resetAccumulator(t)
	// Do NOT stage the file; point actions.MODEL_DIR at an empty temp dir.
	setModelDir(t, t.TempDir())
	storeRoot := t.TempDir()

	runner := buildRunner(t, storeRoot, map[string]any{
		"datapath":           tsBase + "/Time",
		"datatype":           "float64",
		"outputformat":       "console",
		"accumulate-results": true,
	})

	if err := runner.Run(); err == nil {
		t.Fatal("expected an error for a missing results file, got nil")
	}
}

// TestRasExtractRun_AttributeMode asserts the adapter's attribute branch is
// wired correctly end-to-end (values are unit-covered; this pins the branch).
func TestRasExtractRun_AttributeMode(t *testing.T) {
	resetAccumulator(t)
	stageModelDir(t)
	storeRoot := t.TempDir()

	runner := buildRunner(t, storeRoot, map[string]any{
		"block-name":         "summary_attributes",
		"datapath":           summaryGroup,
		"attributes":         true,
		"colnames":           []any{"Solution"},
		"outputformat":       "json",
		"accumulate-results": true,
	})

	if err := runner.Run(); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	block := blockFor[float32](t, "summary_attributes", "attributes")
	if v := block.Record["Solution"]; v != "Unsteady Finished Successfully" {
		t.Errorf("Solution = %v, want %q", v, "Unsteady Finished Successfully")
	}
}

// =============================================================================
// small helpers
// =============================================================================

// toFloat coerces a summary value (any) to float64 for comparison.
func toFloat(t *testing.T, v any) float64 {
	t.Helper()
	switch x := v.(type) {
	case float32:
		return float64(x)
	case float64:
		return x
	default:
		t.Fatalf("expected a float summary value, got %T", v)
		return 0
	}
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func topKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
