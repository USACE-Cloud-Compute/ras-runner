package run

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"ras-runner/internal/actions"
	"testing"

	"github.com/usace-cloud-compute/cc-go-sdk"
)

// TestRunUnsteadyMuncieAction runs the Muncie unsteady-simulation action
// end-to-end against the local filesystem.
//
// It mirrors the production wiring for a CC run:
//  1. stage the model inputs (testdata) into the model directory (sim/model);
//  2. load the payload, which is configured for a local FS store rooted at the
//     output directory (sim/output);
//  3. connect the store and run the model; the action writes the results HDF
//     and the RAS log into the output store.
//
// The model directory and the output store root are temp dirs for the duration
// of the test. The action requires the RAS runtime (run-model.sh + RasUnsteady);
// it is skipped when that runtime is not present so the suite still passes on
// machines without RAS installed.
func TestRunUnsteadyMuncieAction(t *testing.T) {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if !actions.FileExists(actions.MODEL_SCRIPT_PATH + "/" + actions.MODEL_SCRIPT) {
		t.Skipf("RAS runtime not found at %s/%s; skipping unsteady-simulation run", actions.MODEL_SCRIPT_PATH, actions.MODEL_SCRIPT)
	}

	filesrc := "./testdata"

	// The model directory is a package-level var initialized at import; override
	// it directly (t.Setenv would be too late) and restore it on cleanup.
	origModelDir := actions.MODEL_DIR
	actions.MODEL_DIR = filepath.Join(t.TempDir(), "model")
	t.Cleanup(func() { actions.MODEL_DIR = origModelDir })

	// Stage the model inputs in the model directory.
	if err := os.MkdirAll(actions.MODEL_DIR, 0o755); err != nil {
		t.Fatalf("create model dir: %v", err)
	}
	if err := os.CopyFS(actions.MODEL_DIR, os.DirFS(filesrc)); err != nil {
		t.Fatalf("stage model inputs into %s: %v", actions.MODEL_DIR, err)
	}

	// The output directory is the local store's root.
	storeRoot := filepath.Join(t.TempDir(), "output")
	// BlockFS.PutObject does not create parent directories for a reader source,
	// so pre-create the "output" subdirectory the payload's output paths land in.
	if err := os.MkdirAll(filepath.Join(storeRoot, "output"), 0o755); err != nil {
		t.Fatalf("create output dir: %v", err)
	}

	// Load the payload.
	f, err := os.Open(filepath.Join(filesrc, "run-unsteady.payload.json"))
	if err != nil {
		t.Fatalf("open payload: %v", err)
	}
	defer f.Close()
	var payload cc.Payload
	if err := json.NewDecoder(f).Decode(&payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(payload.Actions) == 0 {
		t.Fatal("payload has no actions")
	}

	// Point the local FS store's root at the output directory and connect it.
	for i := range payload.Stores {
		if payload.Stores[i].StoreType == "FS" {
			payload.Stores[i].Parameters["root"] = storeRoot
		}
	}
	cc.RegisterStoreTypes()
	if err := cc.ConnectStores(&payload.Stores); err != nil {
		t.Fatalf("connect stores: %v", err)
	}

	pm := &cc.PluginManager{Payload: payload}
	for i := range pm.Actions {
		pm.Actions[i].IOManager.SetParent(&pm.IOManager)
	}

	runner := UnsteadySimulationAction{
		ActionRunnerBase: cc.ActionRunnerBase{
			ActionName:    "unsteady-simulation",
			Action:        pm.Actions[0],
			PluginManager: pm,
		},
	}
	if err := runner.Run(); err != nil {
		t.Fatalf("run unsteady-simulation: %v", err)
	}

	// The action Put()s the results HDF and the RAS log to the output store.
	for _, want := range []string{
		"output/Muncie_output.p04.hdf",
		"output/rasoutput.log",
	} {
		if _, err := os.Stat(filepath.Join(storeRoot, want)); err != nil {
			t.Errorf("expected output %q in the store: %v", want, err)
		}
	}
}
