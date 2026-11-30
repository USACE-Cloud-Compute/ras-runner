//go:build unit

package actions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	cc "github.com/usace-cloud-compute/cc-go-sdk"
)

const skipDSSDir = "testdata/update-bfile-skip-dss"

// newSkipDSSRunner builds the runner with bFile "src.b01" and the given ModelDir.
func newSkipDSSRunner(modelDir string) *UpdateBfileSkipDSSAction {
	return &UpdateBfileSkipDSSAction{
		ActionRunnerBase: cc.ActionRunnerBase{
			ActionName: "update-bfile-skip-dss",
			Action: cc.Action{
				Type:        "update-bfile-skip-dss",
				Description: "update bfile",
				IOManager: cc.IOManager{
					Attributes: cc.PayloadAttributes{"bFile": "src.b01"},
				},
			},
		},
		ModelDir: modelDir,
	}
}

func TestUpdateBfileSkipDSS_AppendsBlock(t *testing.T) {
	modelDir := t.TempDir()
	staged := filepath.Join(modelDir, "src.b01")
	copyFile(t, filepath.Join(skipDSSDir, "src.b01"), staged)
	orig, err := os.ReadFile(staged)
	if err != nil {
		t.Fatalf("read staged fixture: %v", err)
	}
	if strings.Contains(string(orig), SKIPDSS) {
		t.Fatalf("fixture unexpectedly already contains the SKIPDSS block") // non-tautology guard
	}
	if err := newSkipDSSRunner(modelDir).Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, err := os.ReadFile(staged)
	if err != nil {
		t.Fatalf("re-read staged fixture: %v", err)
	}
	want := append(append([]byte{}, orig...), append([]byte("\n"), []byte(SKIPDSS)...)...)
	if string(got) != string(want) {
		t.Fatalf("content mismatch:\ngot:  %q\nwant: %q", got, want)
	}
	if n := strings.Count(string(got), SKIPDSS); n != 1 {
		t.Fatalf("SKIPDSS appears %d times, want 1", n)
	}
	// NOTE: the action calls os.WriteFile(path, bytes, 0600), but on an
	// existing file the 0600 mode argument is ignored by the kernel (it is
	// only applied at creation time), so the pre-existing mode is preserved.
	// The content assertions above are the real coverage here.
}

func TestUpdateBfileSkipDSS_Idempotent(t *testing.T) {
	modelDir := t.TempDir()
	staged := filepath.Join(modelDir, "src.b01")
	copyFile(t, filepath.Join(skipDSSDir, "src.b01"), staged)
	orig, err := os.ReadFile(staged)
	if err != nil {
		t.Fatalf("read staged fixture: %v", err)
	}
	seeded := append(append([]byte{}, orig...), append([]byte("\n"), []byte(SKIPDSS)...)...)
	if err := os.WriteFile(staged, seeded, 0600); err != nil {
		t.Fatalf("seed staged fixture: %v", err)
	}
	if err := newSkipDSSRunner(modelDir).Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, err := os.ReadFile(staged)
	if err != nil {
		t.Fatalf("re-read staged fixture: %v", err)
	}
	if string(got) != string(seeded) {
		t.Fatalf("file changed though SKIPDSS already present:\n%s", got)
	}
	if n := strings.Count(string(got), SKIPDSS); n != 1 {
		t.Fatalf("SKIPDSS appears %d times, want 1", n)
	}
}

func TestUpdateBfileSkipDSS_MissingBFile(t *testing.T) {
	modelDir := t.TempDir() // nothing staged
	runner := newSkipDSSRunner(modelDir)
	runner.Action.Attributes["bFile"] = "missing.b01"
	err := runner.Run()
	if err == nil {
		t.Fatal("expected error for missing bFile")
	}
	for _, want := range []string{
		"was not found in local directory",
		"copy-local",
		filepath.Join(modelDir, "missing.b01"),
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err, want)
		}
	}
}

func TestUpdateBfileSkipDSS_ModelDirFallback(t *testing.T) {
	modelDir := t.TempDir()
	staged := filepath.Join(modelDir, "src.b01")
	copyFile(t, filepath.Join(skipDSSDir, "src.b01"), staged)
	setModelDir(t, modelDir)
	runner := newSkipDSSRunner("") // ModelDir field left empty -> falls back to actions.MODEL_DIR
	if err := runner.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, err := os.ReadFile(staged)
	if err != nil {
		t.Fatalf("re-read staged fixture: %v", err)
	}
	if !strings.HasSuffix(string(got), SKIPDSS) {
		t.Fatalf("fallback path did not append SKIPDSS")
	}
}
