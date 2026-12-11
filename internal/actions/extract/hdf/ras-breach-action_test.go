// Test for the ras-breach-extract action (ras-breach-action.go).
//
// Direct tests of the pure logic in ras-breach-action.go / ras-breach-extract.go
// plus the Run() error path that needs no HDF5 file. No cc.PluginManager beyond
// the in-memory helper below, no CC env, no RAS_RUNNER_TEST_DATA. The HDF5 C
// library is still required because TestRasBreachRun_MissingFile calls
// util.OpenFile (rides on hdf5-base in CI).
//
// See docs/plans/test/ras-breach-action.md for the full plan, goldens, and the
// verification matrix.
//
// TestReadFixedStringArray_Repro reproduces a bug in the go-hdf5 binding's
// Attribute.ReadFixedStringArray: it allocates buffer space for only ONE
// element when reading a multi-element fixed-length string attribute, so
// parseStringBufferToMatrix slices past the end of the (too-short) Go string.
// It exists so the go-hdf5 maintainers can debug the Read path. Once the
// binding is fixed, this test should pass and a real end-to-end Run() test can
// be added.
package hdf

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	cc "github.com/usace-cloud-compute/cc-go-sdk"
	"github.com/usace-cloud-compute/go-hdf5"
)

// synFields is the Variable_Unit column layout for the synthetic breach data:
// five known RAS column names at indices 0-4 plus three padding names.
var synFields = [][]string{
	{"Stage HW"},
	{"Stage TW"},
	{"Bottom-Width"},
	{"Breach Flow"},
	{"Breach Velocity"},
	{"x"},
	{"y"},
	{"z"},
}

// synBreachDataC1 is the "breached" connection: BreachAtTime=2.0 is the exact
// upper bound of the [Time[1], Time[2]] interval, so breachAtTimeIndex returns
// i-1 = 1. Column layout:
//
//	col0 Stage HW       [10, 11, 12, 13, 14]
//	col1 Stage TW       [5, 6, 7, 8, 9]
//	col2 Bottom-Width   [1, 2, 3, 4, 5]
//	col3 Breach Flow    [0, 10, 20, 30, 40]
//	col4 Breach Velocity[0, 2, 3, 1, 0]   -> first >1.5 at i=1, first <1.5 after at i=3
//
// Golden: Breached=true, BreachIndex=1, MaxHW=14, MaxTW=9, MaxBottomWidth=5,
// MaxFlow=40, HWAtBreach=11, TWAtBreach=6, Duration=time[3]-time[1]=2.0.
func synBreachDataC1() *BreachData {
	return &BreachData{
		BreachAt:     "2025-01-01 12:00:00",
		BreachAtTime: 2.0,
		TimeInDays:   []float64{0, 1, 2, 3, 4},
		BreachingVariablesData: [][]float32{
			{10, 11, 12, 13, 14}, // Stage HW
			{5, 6, 7, 8, 9},      // Stage TW
			{1, 2, 3, 4, 5},      // Bottom-Width
			{0, 10, 20, 30, 40},  // Breach Flow
			{0, 2, 3, 1, 0},      // Breach Velocity
			{0, 0, 0, 0, 0},      // padding
			{0, 0, 0, 0, 0},      // padding
			{0, 0, 0, 0, 0},      // padding
		},
		fields: synFields,
	}
}

// synBreachDataC2 is the "not breached" connection: BreachAtTime is NaN, so
// BreachIndex must be -1 and HWAtBreach/TWAtBreach must be NaN. Only the
// velocity column is non-zero: [0, 2, 0, 0, 0] -> first >1.5 at i=1, first
// <1.5 after at i=2 -> Duration = time[2]-time[1] = 1.0 (same as a crossing
// case but from a different crossing — the non-tautology pin).
func synBreachDataC2() *BreachData {
	return &BreachData{
		BreachAt:     "",
		BreachAtTime: float32(math.NaN()),
		TimeInDays:   []float64{0, 1, 2, 3, 4},
		BreachingVariablesData: [][]float32{
			{0, 0, 0, 0, 0}, // Stage HW
			{0, 0, 0, 0, 0}, // Stage TW
			{0, 0, 0, 0, 0}, // Bottom-Width
			{0, 0, 0, 0, 0}, // Breach Flow
			{0, 2, 0, 0, 0}, // Breach Velocity
			{0, 0, 0, 0, 0},
			{0, 0, 0, 0, 0},
			{0, 0, 0, 0, 0},
		},
		fields: synFields,
	}
}

// synRecordsC1C2 builds the two BreachRecords the logic tests assert on, via
// GetBreachRecord with event "ev-123" (the value the missing-file test uses for
// PluginManager.EventIdentifier).
func synRecordsC1C2() []BreachRecord {
	return []BreachRecord{
		GetBreachRecord("ev-123", "FA1", "C1", synBreachDataC1()),
		GetBreachRecord("ev-123", "FA1", "C2", synBreachDataC2()),
	}
}

// buildBreachRunner builds an in-memory cc.Payload (payload-level
// modelPrefix/plan, one FS store rooted at storeRoot, one output DataSource
// "breachout" with Paths["extract"], one ras-breach-extract action), connects
// the stores, wires the PluginManager, and returns a ready *RasBreachExtractAction.
func buildBreachRunner(t *testing.T, storeRoot string) *RasBreachExtractAction {
	t.Helper()
	payload := cc.Payload{
		IOManager: cc.IOManager{
			Attributes: cc.PayloadAttributes{
				"modelPrefix": "synthetic",
				"plan":        "01",
			},
			Stores: []cc.DataStore{{
				Name:       "data",
				StoreType:  "FS",
				Parameters: cc.PayloadAttributes{"root": storeRoot},
			}},
			Outputs: []cc.DataSource{{
				Name:      "breachout",
				StoreName: "data",
				Paths:     map[string]string{"extract": "extract/ras-breach.json"},
			}},
		},
		Actions: []cc.Action{{
			IOManager: cc.IOManager{
				Attributes: cc.PayloadAttributes{
					"outputDataSource": "breachout",
				},
			},
			Name: "ras-breach-extract",
			Type: "ras-breach-extract",
		}},
	}

	// BlockFS.PutObject does not create parent directories for a reader source;
	// pre-create the output dir the payload's extract path lands in.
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
	pm.EventIdentifier = "ev-123" // production gets this from CC_EVENT_IDENTIFIER

	return &RasBreachExtractAction{ActionRunnerBase: cc.ActionRunnerBase{
		ActionName:    "ras-breach-extract",
		Action:        pm.Actions[0],
		PluginManager: pm,
	}}
}

// =============================================================================
// breachAtTimeIndex
// =============================================================================

func TestBreachAtTimeIndex_Breached(t *testing.T) {
	if got := breachAtTimeIndex(synBreachDataC1()); got != 1 {
		t.Fatalf("breachAtTimeIndex = %d, want 1", got)
	}
}

func TestBreachAtTimeIndex_NaN(t *testing.T) {
	if got := breachAtTimeIndex(synBreachDataC2()); got != -1 {
		t.Fatalf("breachAtTimeIndex = %d, want -1 for NaN BreachAtTime", got)
	}
}

func TestBreachAtTimeIndex_NotInSeries(t *testing.T) {
	bd := synBreachDataC1()
	bd.BreachAtTime = 99.0 // past the last timestep
	if got := breachAtTimeIndex(bd); got != -1 {
		t.Fatalf("breachAtTimeIndex = %d, want -1 for a time past the series", got)
	}
}

func TestBreachAtTimeIndex_ExactBoundary(t *testing.T) {
	// BreachAtTime == TimeInDays[1] exactly (the LOWER bound of [Time[1],
	// Time[2]]): the first matching interval is [Time[0], Time[1]] (i=1,
	// because Time[0] <= 1.0 <= Time[1]), so the function returns i-1 = 0 —
	// NOT 1. This pins the i-1 (not i) return: an off-by-one would give 1.
	bd := synBreachDataC1()
	bd.BreachAtTime = 1.0
	if got := breachAtTimeIndex(bd); got != 0 {
		t.Fatalf("breachAtTimeIndex = %d, want 0 (i-1 branch at the lower bound)", got)
	}
}

// =============================================================================
// getThresholdDuration
// =============================================================================

func TestGetThresholdDuration_Normal(t *testing.T) {
	// velocity [0,2,3,1,0]: first >1.5 at i=1, first <1.5 after that at i=3.
	got := getThresholdDuration([]float32{0, 2, 3, 1, 0}, []float64{0, 1, 2, 3, 4}, 1.5)
	if got != 2.0 {
		t.Fatalf("getThresholdDuration = %v, want 2.0 (time[3]-time[1])", got)
	}
}

func TestGetThresholdDuration_NeverExceeds(t *testing.T) {
	got := getThresholdDuration([]float32{0, 0, 0, 0, 0}, []float64{0, 1, 2, 3, 4}, 1.5)
	if got != 0.0 {
		t.Fatalf("getThresholdDuration = %v, want 0.0 when never above threshold", got)
	}
}

func TestGetThresholdDuration_NeverDropsBelow(t *testing.T) {
	// Wrinkle W5: velocity stays above threshold to the end, so endIndex stays
	// 0 and the return is time[0]-time[startIndex] (negative). Pins current
	// behavior; a future fix changes this test intentionally.
	got := getThresholdDuration([]float32{0, 2, 3, 3, 3}, []float64{0, 1, 2, 3, 4}, 1.5)
	if got != -1.0 {
		t.Fatalf("getThresholdDuration = %v, want -1.0 (time[0]-time[1]) for the never-drops-below edge", got)
	}
}

// =============================================================================
// Max
// =============================================================================

func TestMax_NaNHandling(t *testing.T) {
	if got := Max([]float32{float32(math.NaN()), 3, 5}); got != 5 {
		t.Errorf("Max([NaN,3,5]) = %v, want 5", got)
	}
	if got := Max([]float32{4, float32(math.NaN()), 2}); got != 4 {
		t.Errorf("Max([4,NaN,2]) = %v, want 4", got)
	}
	if got := Max([]float32{float32(math.NaN()), float32(math.NaN()), 2}); got != 2 {
		t.Errorf("Max([NaN,NaN,2]) = %v, want 2", got)
	}
}

// =============================================================================
// BreachData.ColumnIndexMap
// =============================================================================

func TestColumnIndexMap_AllColumns(t *testing.T) {
	got := synBreachDataC1().ColumnIndexMap()
	want := map[string]int{
		"Stage HW":        0,
		"Stage TW":        1,
		"Bottom-Width":    2,
		"Breach Flow":     3,
		"Breach Velocity": 4,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ColumnIndexMap = %v, want %v", got, want)
	}
}

// =============================================================================
// GetBreachRecord
// =============================================================================

func TestGetBreachRecord_Breached(t *testing.T) {
	br := GetBreachRecord("ev-123", "FA1", "C1", synBreachDataC1())
	if br.Event != "ev-123" {
		t.Errorf("Event = %q, want %q", br.Event, "ev-123")
	}
	if br.FlowArea2D != "FA1" {
		t.Errorf("FlowArea2D = %q, want %q", br.FlowArea2D, "FA1")
	}
	if br.SaConn != "C1" {
		t.Errorf("SaConn = %q, want %q", br.SaConn, "C1")
	}
	if !br.Breached {
		t.Errorf("Breached = false, want true")
	}
	if math.IsNaN(float64(br.BreachStartTime)) || br.BreachStartTime != 2.0 {
		t.Errorf("BreachStartTime = %v, want 2.0", br.BreachStartTime)
	}
	if br.BreachIndex != 1 {
		t.Errorf("BreachIndex = %d, want 1", br.BreachIndex)
	}
	if br.MaxHW != 14 {
		t.Errorf("MaxHW = %v, want 14 (Stage HW col0)", br.MaxHW)
	}
	if br.MaxTW != 9 {
		t.Errorf("MaxTW = %v, want 9 (Stage TW col1)", br.MaxTW)
	}
	if br.MaxFlow != 40 {
		t.Errorf("MaxFlow = %v, want 40 (Breach Flow col3)", br.MaxFlow)
	}
	if br.MaxBottomWidth != 5 {
		t.Errorf("MaxBottomWidth = %v, want 5 (Bottom-Width col2)", br.MaxBottomWidth)
	}
	if br.HWAtBreach != 11 {
		t.Errorf("HWAtBreach = %v, want 11 (Stage HW at index 1)", br.HWAtBreach)
	}
	if br.TWAtBreach != 6 {
		t.Errorf("TWAtBreach = %v, want 6 (Stage TW at index 1)", br.TWAtBreach)
	}
	if br.BreachProgressionDuration != 2.0 {
		t.Errorf("BreachProgressionDuration = %v, want 2.0 (velocity [0,2,3,1,0]: above 1.5 for i=1..2)", br.BreachProgressionDuration)
	}
}

func TestGetBreachRecord_NotBreached(t *testing.T) {
	br := GetBreachRecord("ev-123", "FA1", "C2", synBreachDataC2())
	if br.Breached {
		t.Errorf("Breached = true, want false for NaN BreachAtTime")
	}
	if !math.IsNaN(float64(br.BreachStartTime)) {
		t.Errorf("BreachStartTime = %v, want NaN", br.BreachStartTime)
	}
	if br.BreachIndex != -1 {
		t.Errorf("BreachIndex = %d, want -1", br.BreachIndex)
	}
	if !math.IsNaN(float64(br.HWAtBreach)) {
		t.Errorf("HWAtBreach = %v, want NaN when BreachIndex == -1", br.HWAtBreach)
	}
	if !math.IsNaN(float64(br.TWAtBreach)) {
		t.Errorf("TWAtBreach = %v, want NaN when BreachIndex == -1", br.TWAtBreach)
	}
	if br.MaxHW != 0 || br.MaxTW != 0 || br.MaxFlow != 0 || br.MaxBottomWidth != 0 {
		t.Errorf("Max* = HW %v TW %v Flow %v BW %v, want all 0", br.MaxHW, br.MaxTW, br.MaxFlow, br.MaxBottomWidth)
	}
	if br.BreachProgressionDuration != 1.0 {
		t.Errorf("BreachProgressionDuration = %v, want 1.0 (velocity [0,2,0,0,0] crosses once)", br.BreachProgressionDuration)
	}
}

// =============================================================================
// breachRecordsToJsonAccumulatorMap
// =============================================================================

func TestBreachRecordsToJSONAccumulatorMap_NaNSafe(t *testing.T) {
	rec := BreachRecord{
		Event:                     "e",
		FlowArea2D:                "FA1",
		SaConn:                    "C2",
		Breached:                  false,
		BreachStartTime:           float32(math.NaN()),
		BreachIndex:               -1,
		MaxHW:                     0,
		MaxTW:                     0,
		MaxFlow:                   0,
		MaxBottomWidth:            0,
		BreachProgressionDuration: 1.0,
		HWAtBreach:                float32(math.NaN()),
		TWAtBreach:                float32(math.NaN()),
	}
	maps := breachRecordsToJsonAccumulatorMap([]BreachRecord{rec})
	if len(maps) != 1 {
		t.Fatalf("got %d maps, want 1", len(maps))
	}
	m := maps[0]
	for _, k := range []string{"HWAtBreach", "TWAtBreach", "BreachStartTime"} {
		if m[k] != nil {
			t.Errorf("map[%q] = %v, want nil (NaN must map to nil)", k, m[k])
		}
	}
	// Non-NaN float fields stay concrete (not nil).
	if v, ok := m["MaxHW"].(float32); !ok || v != 0 {
		t.Errorf("map[MaxHW] = %v (%T), want float32 0", m["MaxHW"], m["MaxHW"])
	}
	if v, ok := m["BreachProgressionDuration"].(float64); !ok || v != 1.0 {
		t.Errorf("map[BreachProgressionDuration] = %v (%T), want float64 1.0", m["BreachProgressionDuration"], m["BreachProgressionDuration"])
	}
	if v, ok := m["SaConn"].(string); !ok || v != "C2" {
		t.Errorf("map[SaConn] = %v (%T), want string C2", m["SaConn"], m["SaConn"])
	}
}

func TestBreachRecordsToJSONAccumulatorMap_FieldNames(t *testing.T) {
	maps := breachRecordsToJsonAccumulatorMap(synRecordsC1C2())
	want := map[string]bool{
		"Event": true, "FlowArea2D": true, "SaConn": true, "Breached": true,
		"BreachStartTime": true, "BreachIndex": true, "MaxHW": true, "MaxTW": true,
		"MaxFlow": true, "MaxBottomWidth": true, "BreachProgressionDuration": true,
		"HWAtBreach": true, "TWAtBreach": true,
	}
	for _, m := range maps {
		if len(m) != len(want) {
			t.Fatalf("record map has %d keys, want %d: %v", len(m), len(want), m)
		}
		for k := range m {
			if !want[k] {
				t.Errorf("unexpected key %q in record map (struct field renamed?)", k)
			}
		}
	}
}

// =============================================================================
// JsonBreachDataExtractWriter.Write
// =============================================================================

func TestJsonBreachDataExtractWriter_Write(t *testing.T) {
	resetAccumulator(t)
	w := JsonBreachDataExtractWriter{blockname: "breach_records"}
	recs := synRecordsC1C2()
	if err := w.Write(recs); err != nil {
		t.Fatalf("Write returned error: %v (must be nil)", err)
	}
	entries := writerAccumulator.Data["breach_records"]
	if len(entries) != 2 {
		t.Fatalf("got %d accumulator entries, want 2 (one per SaConn)", len(entries))
	}
	block := blockFor[float32](t, "breach_records", "C1")
	want := "/Results/Unsteady/Output/Output Blocks/Base Output/Unsteady Time Series/2D Flow Areas/C1/2D Hyd Conn"
	if block.Dataset != want {
		t.Fatalf("Dataset = %q, want %q", block.Dataset, want)
	}
	if v := block.Record["SaConn"]; v != "C1" {
		t.Errorf("Record[SaConn] = %v, want C1", v)
	}
	if v := block.Record["Event"]; v != "ev-123" {
		t.Errorf("Record[Event] = %v, want ev-123", v)
	}
	// C2 entry present too (blockFor fails the test if absent).
	blockFor[float32](t, "breach_records", "C2")
}

// =============================================================================
// Run() — error path (no HDF5 file, no store)
// =============================================================================

func TestRasBreachRun_MissingFile(t *testing.T) {
	resetAccumulator(t)
	// Point actions.MODEL_DIR at an empty temp dir and do NOT stage a file:
	// NewRasBreachData -> util.OpenFile must fail and Run() must return it.
	setModelDir(t, t.TempDir())

	runner := buildBreachRunner(t, t.TempDir())
	if err := runner.Run(); err == nil {
		t.Fatal("expected an error for a missing results file, got nil")
	}
	// The exact message is HDF5-binding-specific; assert non-nil only.
}

// =============================================================================
// Run() — end-to-end (synthetic HDF5, in-memory payload, FS output store)
// =============================================================================

// buildSyntheticBreachHdf writes a small RAS-results-shaped HDF5 file with one
// 2D flow area (FA1) and two connections:
//   - C1 "breached":  Breach at Time (Days) = 2.0
//   - C2 "not breached": Breach at Time (Days) = NaN
//
// The C1/C2 column values are the same as the synthetic BreachData literals
// used by the pure logic tests (synBreachDataC1/C2), so the full record
// golden is the one documented there:
//
//	C1: Breached=true, BreachIndex=1, MaxHW=14, MaxTW=9, MaxFlow=40,
//	    MaxBottomWidth=5, HWAtBreach=11, TWAtBreach=6, Duration=2.0
//	C2: Breached=false, BreachIndex=-1, HWAtBreach/TWAtBreach/BreachStartTime
//	    NaN (null in JSON), Max* = 0, Duration=1.0
//
// Column layout: 5 known RAS column names followed by 3 padding names,
// matching synFields. The time series is [0, 1, 2, 3, 4].
func buildSyntheticBreachHdf(t *testing.T, path string) {
	t.Helper()

	f, err := hdf5.CreateFile(path, hdf5.F_ACC_TRUNC)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	defer f.Close()

	// CreateGroup does not create intermediate groups, so build the nested
	// path one level at a time.
	var g *hdf5.Group
	g, err = f.CreateGroup("Results")
	if err != nil {
		t.Fatalf("CreateGroup(Results): %v", err)
	}
	defer g.Close()
	for _, seg := range []string{"Unsteady", "Output", "Output Blocks", "Base Output", "Unsteady Time Series"} {
		g, err = g.CreateGroup(seg)
		if err != nil {
			t.Fatalf("CreateGroup(%s): %v", seg, err)
		}
		defer g.Close()
	}

	// Time: float64 {5}.
	timeData := []float64{0, 1, 2, 3, 4}
	spT, err := hdf5.CreateSimpleDataspace([]uint{5}, []uint{5})
	if err != nil {
		t.Fatalf("CreateSimpleDataspace(Time): %v", err)
	}
	defer spT.Close()
	dsT, err := g.CreateDataset("Time", hdf5.T_NATIVE_DOUBLE, spT)
	if err != nil {
		t.Fatalf("CreateDataset(Time): %v", err)
	}
	defer dsT.Close()
	if err := dsT.Write(&timeData); err != nil {
		t.Fatalf("Write(Time): %v", err)
	}

	// FA1 / 2D Hyd Conn group (one level at a time, as above).
	var gFA *hdf5.Group
	gFA, err = g.CreateGroup("2D Flow Areas")
	if err != nil {
		t.Fatalf("CreateGroup(2D Flow Areas): %v", err)
	}
	defer gFA.Close()
	gFA, err = gFA.CreateGroup("FA1")
	if err != nil {
		t.Fatalf("CreateGroup(FA1): %v", err)
	}
	defer gFA.Close()
	gFA, err = gFA.CreateGroup("2D Hyd Conn")
	if err != nil {
		t.Fatalf("CreateGroup(2D Hyd Conn): %v", err)
	}
	defer gFA.Close()

	// The Breaching Variables dataset is {rows=time, cols=variables} and is
	// read column-wise (readBreachData: BreachingVariablesData[column][time]).
	// The go-hdf5 binding's Dataset.Write stores a flat slice as HDF5
	// column-major, so a flat write of the variables-by-time layout below
	// (HDF5 row = variable, HDF5 col = time) is read back as
	// BreachingVariablesData[variable][time] — the natural RAS orientation.
	// c1Data/c2Data match synBreachDataC1/C2's BreachingVariablesData (8
	// variables x 5 time).
	c1Data := []float32{
		10, 11, 12, 13, 14, // Stage HW
		5, 6, 7, 8, 9,      // Stage TW
		1, 2, 3, 4, 5,      // Bottom-Width
		0, 10, 20, 30, 40,  // Breach Flow
		0, 2, 3, 1, 0,      // Breach Velocity
		0, 0, 0, 0, 0,      // padding
		0, 0, 0, 0, 0,      // padding
		0, 0, 0, 0, 0,      // padding
	}
	c2Data := []float32{
		0, 0, 0, 0, 0,
		0, 0, 0, 0, 0,
		0, 0, 0, 0, 0,
		0, 0, 0, 0, 0,
		0, 2, 0, 0, 0, // Breach Velocity
		0, 0, 0, 0, 0,
		0, 0, 0, 0, 0,
		0, 0, 0, 0, 0,
	}
	// transposedToRowMajor reshapes a column-major flat buffer (as written by
	// the binding) into a row-major flat buffer, so that the binding's
	// column-major write yields HDF5 rows = variables, cols = time.
	transposedToRowMajor := func(src []float32) []float32 {
		rows, cols := 5, 8 // HDF5 dataspace {5,8}
		dst := make([]float32, rows*cols)
		for r := 0; r < rows; r++ {
			for c := 0; c < cols; c++ {
				dst[r*cols+c] = src[c*rows+r]
			}
		}
		return dst
	}
	for _, conn := range []struct {
		name   string
		data   []float32
		breach string
		atTime float32
	}{
		{"C1", c1Data, "2025-01-01 12:00:00", 2.0},
		{"C2", c2Data, "", float32(math.NaN())},
	} {
		gc, err := gFA.CreateGroup(conn.name)
		if err != nil {
			t.Fatalf("CreateGroup(%s): %v", conn.name, err)
		}
		defer gc.Close()
		sp, err := hdf5.CreateSimpleDataspace([]uint{5, 8}, []uint{5, 8})
		if err != nil {
			t.Fatalf("CreateSimpleDataspace(%s): %v", conn.name, err)
		}
		defer sp.Close()
		ds, err := gc.CreateDataset("Breaching Variables", hdf5.T_NATIVE_FLOAT, sp)
		if err != nil {
			t.Fatalf("CreateDataset(%s/Breaching Variables): %v", conn.name, err)
		}
		defer ds.Close()
		// Write the column-major (variable-major) buffer; the binding stores
		// it as HDF5 column-major, yielding rows=variables, cols=time.
		writeBuf := transposedToRowMajor(conn.data)
		if err := ds.Write(&writeBuf); err != nil {
			t.Fatalf("Write(%s/Breaching Variables): %v", conn.name, err)
		}

		// Breach at: variable-length string attribute.
		sdt, err := hdf5.T_GO_STRING.Copy()
		if err != nil {
			t.Fatalf("T_GO_STRING.Copy: %v", err)
		}
		defer sdt.Close()
		sp1, err := hdf5.CreateSimpleDataspace(nil, nil)
		if err != nil {
			t.Fatalf("CreateSimpleDataspace(scalar): %v", err)
		}
		defer sp1.Close()
		ab, err := ds.CreateAttribute("Breach at", sdt, sp1)
		if err != nil {
			t.Fatalf("CreateAttribute(Breach at, %s): %v", conn.name, err)
		}
		if err := ab.Write(conn.breach, sdt); err != nil {
			t.Fatalf("Write(Breach at, %s): %v", conn.name, err)
		}
		ab.Close()

		// Breach at Time (Days): float32 scalar attribute.
		fdt, err := hdf5.NewDataTypeFromType(reflect.TypeOf(float32(0)))
		if err != nil {
			t.Fatalf("NewDataTypeFromType(float32): %v", err)
		}
		defer fdt.Close()
		at, err := ds.CreateAttribute("Breach at Time (Days)", fdt, sp1)
		if err != nil {
			t.Fatalf("CreateAttribute(Breach at Time, %s): %v", conn.name, err)
		}
		if err := at.Write(conn.atTime, fdt); err != nil {
			t.Fatalf("Write(Breach at Time, %s): %v", conn.name, err)
		}
		at.Close()

		// Variable_Unit: fixed 16-byte string array {8, 1} — one row per
		// column, the column name in the first (and only) cell of the row.
		// The reader's ColumnIndexMap reads fields[i][0] for each row i, so
		// row i's first cell must be column i's name. (The real RAS file uses
		// a {2N, 1} name/unit layout; the reader only consumes the name rows.)
		vdt := hdf5.FixedGoStringDatatype(16)
		spv, err := hdf5.CreateSimpleDataspace([]uint{8, 1}, []uint{8, 1})
		if err != nil {
			t.Fatalf("CreateSimpleDataspace(Variable_Unit): %v", err)
		}
		defer spv.Close()
		av, err := ds.CreateAttribute("Variable_Unit", vdt, spv)
		if err != nil {
			t.Fatalf("CreateAttribute(Variable_Unit, %s): %v", conn.name, err)
		}
		// 8 rows x 16-byte fixed strings (one name per row).
		var vbuf [128]byte
		for i, s := range synFields {
			copy(vbuf[i*16:(i+1)*16], s[0])
		}
		if err := av.Write(&vbuf, vdt); err != nil {
			t.Fatalf("Write(Variable_Unit, %s): %v", conn.name, err)
		}
		av.Close()
	}

	if err := f.Flush(hdf5.F_SCOPE_GLOBAL); err != nil {
		t.Fatalf("Flush(file): %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close(file): %v", err)
	}
}

// TestRasBreachRun_EndToEnd exercises the full RasBreachExtractAction.Run:
// attribute resolution (modelPrefix/plan fall back from the action to the
// payload attributes), the MODEL_DIR results-file path, the HDF5 read of the
// flow area / connection tree, breach record extraction, the JSON marshal and
// the Put to the FS output store. The input is a synthetic RAS-results file
// built at test time (buildSyntheticBreachHdf); the payload is built
// in-memory (buildBreachRunner).
func TestRasBreachRun_EndToEnd(t *testing.T) {
	resetAccumulator(t)

	synPath := filepath.Join(t.TempDir(), "syn.hdf")
	buildSyntheticBreachHdf(t, synPath)

	// Stage the file at the path Run() builds from MODEL_DIR + prefix + plan:
	// <modelDir>/synthetic.p01.tmp.hdf.
	modelDir := t.TempDir()
	if err := copyFile(synPath, filepath.Join(modelDir, "synthetic.p01.tmp.hdf")); err != nil {
		t.Fatalf("failed to stage results file: %v", err)
	}
	setModelDir(t, modelDir)

	runner := buildBreachRunner(t, t.TempDir())
	if err := runner.Run(); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	// The Put landed in the FS store at Paths["extract"]; read it back from
	// the store root buildBreachRunner wired into the runner's payload.
	root, err := runner.PluginManager.Payload.Stores[0].Parameters.GetString("root")
	if err != nil {
		t.Fatalf("no root parameter on the payload store: %v", err)
	}
	out := filepath.Join(root, "extract", "ras-breach.json")
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("expected extracted JSON at %s: %v", out, err)
	}

	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatalf("extracted JSON is not an object: %v", err)
	}
	// The accumulator is writerAccumulatorImpl{Data map[...]}; Data has no
	// JSON tag, so it marshals under the key "Data", and the breach_records
	// block name is the key inside it.
	dataRaw, ok := top["Data"]
	if !ok {
		t.Fatalf("expected top-level key 'Data' in extracted JSON, got keys %v", topKeys(top))
	}
	var dataObj map[string]json.RawMessage
	if err := json.Unmarshal(dataRaw, &dataObj); err != nil {
		t.Fatalf("Data is not an object: %v", err)
	}
	raw, ok := dataObj["breach_records"]
	if !ok {
		t.Fatalf("expected 'breach_records' block in Data, got keys %v", topKeys(dataObj))
	}
	var arr []map[string]map[string]any
	if err := json.Unmarshal(raw, &arr); err != nil {
		t.Fatalf("breach_records is not an array of objects: %v", err)
	}
	if len(arr) != 2 {
		t.Fatalf("breach_records has %d entries, want 2 (one per SaConn)", len(arr))
	}
	byConn := make(map[string]map[string]any, len(arr))
	for _, entry := range arr {
		if len(entry) != 1 {
			t.Fatalf("each breach_records entry must have a single key, got %d", len(entry))
		}
		for saconn, body := range entry {
			want := fmt.Sprintf("/Results/Unsteady/Output/Output Blocks/Base Output/Unsteady Time Series/2D Flow Areas/%s/2D Hyd Conn", saconn)
			if v := body["dataset"]; v != want {
				t.Errorf("entry %s: dataset = %v, want %q", saconn, v, want)
			}
			rec, ok := body["record"].(map[string]any)
			if !ok {
				t.Fatalf("entry %s: record is %T, want object", saconn, body["record"])
			}
			byConn[saconn] = map[string]any{"dataset": body["dataset"], "record": rec}
		}
	}

	// C1: the breached connection — one representative record asserted
	// end-to-end (wiring + Put + JSON round-trip); the full field-by-field
	// golden is covered by TestGetBreachRecord_Breached.
	c1, ok := byConn["C1"]
	if !ok {
		t.Fatalf("missing C1 entry, got %v", byConn)
	}
	rec1 := c1["record"].(map[string]any)
	if v := rec1["Event"]; v != "ev-123" {
		t.Errorf("C1 Event = %v, want ev-123", v)
	}
	if v := rec1["FlowArea2D"]; v != "FA1" {
		t.Errorf("C1 FlowArea2D = %v, want FA1", v)
	}
	if v := rec1["SaConn"]; v != "C1" {
		t.Errorf("C1 SaConn = %v, want C1", v)
	}
	if v := rec1["Breached"]; v != true {
		t.Errorf("C1 Breached = %v, want true", v)
	}
	if v := rec1["BreachIndex"]; v != float64(1) {
		t.Errorf("C1 BreachIndex = %v, want 1", v)
	}
	floatClose(t, rec1["MaxHW"].(float64), 14, 1e-6, "C1 MaxHW")
	floatClose(t, rec1["HWAtBreach"].(float64), 11, 1e-6, "C1 HWAtBreach")
	floatClose(t, rec1["TWAtBreach"].(float64), 6, 1e-6, "C1 TWAtBreach")

	// C2: the not-breached connection — NaN float fields must marshal to
	// JSON null (nil in the map) through the real marshal path.
	c2, ok := byConn["C2"]
	if !ok {
		t.Fatalf("missing C2 entry, got %v", byConn)
	}
	rec2 := c2["record"].(map[string]any)
	if v := rec2["Breached"]; v != false {
		t.Errorf("C2 Breached = %v, want false", v)
	}
	if v := rec2["BreachIndex"]; v != float64(-1) {
		t.Errorf("C2 BreachIndex = %v, want -1", v)
	}
	for _, k := range []string{"HWAtBreach", "TWAtBreach", "BreachStartTime"} {
		if v := rec2[k]; v != nil {
			t.Errorf("C2 %s = %v, want null (NaN must map to nil)", k, v)
		}
	}
}

// =============================================================================
// go-hdf5 binding bug repro: Attribute.ReadFixedStringArray
// =============================================================================

// TestReadFixedStringArray_Repro writes a small 2x2 fixed-length string
// attribute to a temp HDF5 file, then reads it back through the go-hdf5
// binding's ReadFixedStringArray. The binding's Read path allocates buffer
// space for only ONE element (dlen+1 bytes), so for a multi-element array the
// Go string is too short and parseStringBufferToMatrix panics with a slice
// bounds error. This test should PASS once the binding's Read allocates
// rows*cols*dlen bytes for fixed-length string attributes.
func TestReadFixedStringArray_Repro(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repro.hdf")

	f, err := hdf5.CreateFile(path, hdf5.F_ACC_TRUNC)
	if err != nil {
		t.Fatalf("CreateFile: %v", err)
	}
	g, err := f.CreateGroup("d")
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	sp0, err := hdf5.CreateSimpleDataspace([]uint{1}, []uint{1})
	if err != nil {
		t.Fatalf("CreateSimpleDataspace: %v", err)
	}
	defer sp0.Close()
	ds, err := g.CreateDataset("x", hdf5.T_NATIVE_FLOAT, sp0)
	if err != nil {
		t.Fatalf("CreateDataset: %v", err)
	}
	defer ds.Close()

	// Fixed-length 16-byte string attribute, 2 rows x 2 cols.
	dt := hdf5.FixedGoStringDatatype(16)
	sp, err := hdf5.CreateSimpleDataspace([]uint{2, 2}, []uint{2, 2})
	if err != nil {
		t.Fatalf("CreateSimpleDataspace(2x2): %v", err)
	}
	defer sp.Close()
	attr, err := ds.CreateAttribute("VU", dt, sp)
	if err != nil {
		t.Fatalf("CreateAttribute: %v", err)
	}
	defer attr.Close()
	var buf [64]byte // 4 elements x 16 bytes
	vals := []string{"a", "b", "c", "d"}
	for i, s := range vals {
		copy(buf[i*16:(i+1)*16], s)
	}
	if err := attr.Write(&buf, dt); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := f.Flush(hdf5.F_SCOPE_GLOBAL); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Read back — this is where the binding bug triggers.
	f2, err := hdf5.OpenFile(path, hdf5.F_ACC_RDONLY)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	defer f2.Close()
	g2, err := f2.OpenGroup("/d")
	if err != nil {
		t.Fatalf("OpenGroup: %v", err)
	}
	defer g2.Close()
	ds2, err := g2.OpenDataset("x")
	if err != nil {
		t.Fatalf("OpenDataset: %v", err)
	}
	defer ds2.Close()
	attr2, err := ds2.OpenAttribute("VU")
	if err != nil {
		t.Fatalf("OpenAttribute: %v", err)
	}
	defer attr2.Close()

	got, err := attr2.ReadFixedStringArray()
	if err != nil {
		t.Fatalf("ReadFixedStringArray: %v", err)
	}
	want := [][]string{{"a", "b"}, {"c", "d"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadFixedStringArray = %v, want %v", got, want)
	}
}
