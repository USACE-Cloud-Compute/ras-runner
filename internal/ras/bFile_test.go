package ras

import (
	"fmt"
	"strconv"
	"testing"
)

// Fixture paths are relative to this package dir. The self-contained testdata/
// convention (GENERAL.md §3) resolves data relative to the package dir, so these
// are not absolute constants — they move with the code if the package is renamed.
// Tests run with CWD = package dir.
const (
	oneBreachFile    = "testdata/DamBreachOverlapDem.b01"
	multiBreachFile  = "testdata/multiDamBreach.b01"
	fragCurvePath    = "testdata/testFragilityCurveOutput.json"
	baldEagleHdfPath = "/BaldEagleDamBrk.g03.hdf" // external fixture; see TestHDFread
	elkAtSuttonBFile = "testdata/ElkRiver_at_Sutton.b01"
)

func TestRead_ElkAtSutton(t *testing.T) {
	bfile, err := InitBFile(elkAtSuttonBFile)
	if err != nil {
		t.Fatalf("InitBFile(%q): %v", elkAtSuttonBFile, err)
	}
	for _, bfileblock := range bfile.BfileBlocks {
		outts, ok := bfileblock.(*OutletTS)
		if ok {
			fmt.Println("Outlet TS found")
			fmt.Println(outts.Name)
			fmt.Println(outts.RowCount)
			return
		}
	}
	t.Fatal("no OutletTS block found")
}
func TestReadModifyWrite_ElkAtSutton(t *testing.T) {
	bfile, err := InitBFile(elkAtSuttonBFile)
	if err != nil {
		t.Fatalf("InitBFile(%q): %v", elkAtSuttonBFile, err)
	}
	for _, bfileblock := range bfile.BfileBlocks {
		outts, ok := bfileblock.(*OutletTS)
		if ok {
			fmt.Println("Outlet TS found")
			fmt.Println(outts.Name)
			fmt.Println(outts.RowCount)
			bytearray, err := outts.ToBytes()
			if err != nil {
				t.Fatalf("ToBytes: %v", err)
			}
			fmt.Println(string(bytearray))
			values := make([]float32, outts.RowCount)
			for idx := 0; idx < len(values); idx++ {
				values[idx] = float32(idx)
			}
			outts.UpdateFloatArray(values)
			bytearray, err = outts.ToBytes()
			if err != nil {
				t.Fatalf("ToBytes (after update): %v", err)
			}
			fmt.Println(string(bytearray))
			return
		}
	}
	t.Fatal("no OutletTS block found")
}
func TestWrite(t *testing.T) {
	bf, err := InitBFile(oneBreachFile) // hold the original for comparison (expected)
	if err != nil {
		t.Fatalf("InitBFile(%q): %v", oneBreachFile, err)
	}
	bfAmmended, err := InitBFile(oneBreachFile) //ammend this one (actual)
	if err != nil {
		t.Fatalf("InitBFile(%q): %v", oneBreachFile, err)
	}
	bfAmmended.SNETidToStructName = make(map[string]int) //ideally I'd create this map from  a geometry HDF associated with this geom.
	bfAmmended.SNETidToStructName["2"] = 2
	err = bfAmmended.AmmendBreachElevations("2", 999)
	if err != nil {
		t.Fatalf("AmmendBreachElevations: %v", err)
	}
	bammend, err := bfAmmended.Write()
	if err != nil {
		t.Fatalf("Write (amended): %v", err)
	}
	b, err := bf.Write()
	if err != nil {
		t.Fatalf("Write (original): %v", err)
	}
	var stringbammed string = string(bammend)
	var stringb string = string(b)

	//ammend should change the string that's written.
	if string(bammend) == string(b) {
		t.Fatal("amended output is identical to original — amendment had no effect")
	}
	fmt.Println(stringbammed)
	fmt.Println(stringb)
}
func TestGetBreachRows(t *testing.T) {
	_, err := InitBFile(oneBreachFile)
	if err != nil {
		t.Fatalf("InitBFile(%q): %v", oneBreachFile, err)
	}
}
func TestRowsIntoCells(t *testing.T) {
	row, err := splitRowsIntoCells("000000010000004500000005")
	if err != nil {
		t.Fatalf("splitRowsIntoCells: %v", err)
	}
	expected := []string{"00000001", "00000045", "00000005"}
	for i := 0; i < len(row); i++ {
		if expected[i] != row[i] {
			t.Fatalf("splitRowsIntoCells[%d] = %q, want %q", i, row[i], expected[i])
		}
	}
}
func TestConvertFloatToBcellValue(t *testing.T) {
	cellValue := convertFloatToBfileCellValue(450.456)
	expected := "450.4560"
	if cellValue != expected {
		t.Fatalf("convertFloatToBfileCellValue(450.456) = %q, want %q", cellValue, expected)
	}
}
func TestEditFailureElevationData(t *testing.T) {
	newFailElev := 432.1
	//set up some fake breach data
	row := make([]string, 1)
	var bd BreachData = BreachData{}
	row[0] = convertFloatToBfileCellValue(123.4)
	rows := [][]string{}
	rows = append(rows, row)
	rows = append(rows, row)
	bd = BreachData{
		FailureElevationRowNum: 1,
		BreachDataRows:         rows,
	}
	bd.UpdateFloat(newFailElev)
	actualFailElev, err := strconv.ParseFloat(bd.BreachDataRows[bd.FailureElevationRowNum][0], 64)
	if err != nil {
		t.Fatalf("ParseFloat: %v", err)
	}
	if actualFailElev != newFailElev {
		t.Fatalf("failure elevation = %v, want %v", actualFailElev, newFailElev)
	}

}

func TestHDFread(t *testing.T) {
	// NOTE: skipped for now — BaldEagleDamBrk.g03.hdf is an external fixture not
	// checked into the package testdata/ dir. Re-enable once it is staged (or the
	// test is retargeted at a checked-in geometry HDF5).
	t.Skip("external fixture not staged")

	bfile, err := InitBFile(oneBreachFile)
	if err != nil {
		t.Fatalf("InitBFile(%q): %v", oneBreachFile, err)
	}
	err = bfile.SetSNetIDToNameFromGeoHDF(baldEagleHdfPath)
	if err != nil {
		t.Fatalf("SetSNetIDToNameFromGeoHDF(%q): %v", baldEagleHdfPath, err)
	}
	if len(bfile.SNETidToStructName) < 10 {
		t.Fatalf("expected >= 10 SNetID mappings, got %d", len(bfile.SNETidToStructName))
	}
	fmt.Print(bfile.SNETidToStructName)
}
