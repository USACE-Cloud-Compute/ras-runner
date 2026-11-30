//go:build integration

package utils

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cc "github.com/usace-cloud-compute/cc-go-sdk"
)

// loadCrtPayload decodes the committed payload fixture from disk. No CcStore,
// no InitPluginManager, no CC_* env — the payload is a plain file
// (GENERAL.md Section 4, step 1).
func loadCrtPayload(t *testing.T) cc.Payload {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(crtSrcDir, "payload-create-ras-tmp"))
	if err != nil {
		t.Fatalf("read payload: %v", err)
	}
	var payload cc.Payload
	if err := json.Unmarshal(b, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return payload
}

// TestCreateRasTmpRun_Adapter exercises the thin Run() adapter: attribute
// parsing, the MODEL_DIR wiring, and the store-backed CopyFileToRemote. It
// deliberately does NOT assert group/attribute content — that is
// MakeRasHdfTmp's job, already covered in the unit tests.
func TestCreateRasTmpRun_Adapter(t *testing.T) {
	payload := loadCrtPayload(t)

	// Stage the source at MODEL_DIR/src.hdf (Run opens MODEL_DIR/src raw).
	modelDir := t.TempDir()
	copyFile(t, filepath.Join(crtSrcDir, "src.hdf"), filepath.Join(modelDir, "src.hdf"))
	setModelDir(t, modelDir)

	// Raw-path wrinkle: the FS store's parameters.root is read at Connect
	// time, so it must be an absolute store dir before connecting.
	storeRoot := t.TempDir()
	payload.Stores[0].Parameters["root"] = storeRoot

	// CopyFileToRemote is store-backed (store.Session.(FileDataStore) +
	// PutObject), so the payload's FS store must be connected — the
	// "no session" shortcut does not apply to this path.
	cc.RegisterStoreTypes()
	if err := cc.ConnectStores(&payload.Stores); err != nil {
		t.Fatalf("ConnectStores: %v", err)
	}

	pm := &cc.PluginManager{Payload: payload}
	pm.IOManager.SetParent(&pm.IOManager)
	for i := range pm.Actions {
		pm.Actions[i].IOManager.SetParent(&pm.IOManager)
	}

	runner := CreateRasTmpAction{
		ActionRunnerBase: cc.ActionRunnerBase{
			ActionName:    "create-ras-tmp",
			Action:        pm.Actions[0],
			PluginManager: pm,
		},
	}

	if err := runner.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// The temp was created under MODEL_DIR (src/local_dest resolved there).
	if _, err := os.Stat(filepath.Join(modelDir, "out.p04.tmp.hdf")); err != nil {
		t.Fatalf("local temp not created: %v", err)
	}
	// The remote copy landed in the store dir (proves CopyFileToRemote).
	if _, err := os.Stat(filepath.Join(storeRoot, "out.p04.tmp.hdf")); err != nil {
		t.Fatalf("remote copy not in store: %v", err)
	}
}

// TestCreateRasTmpRun_AttributeValidation covers the Run() attribute-parsing
// error paths. The first three fail during attribute parsing, before any file
// I/O. The remote_dest check runs only AFTER MakeRasHdfTmp succeeds (Run
// creates the temp file before validating the remote destination), so that
// case stages a real source at MODEL_DIR and asserts the actual error. All
// cases fail before the store is touched — the store is left unconnected
// (Session nil) in every case, proving none reach the remote copy.
func TestCreateRasTmpRun_AttributeValidation(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(a *cc.Action)
		want   string
		// needSrc stages the source fixture at MODEL_DIR/src.hdf; required only
		// for the case that gets past the attribute checks to MakeRasHdfTmp.
		needSrc bool
	}{
		{
			name: "missing src",
			mutate: func(a *cc.Action) {
				delete(a.Attributes, "src")
			},
			want: "action attributes do not include a src",
		},
		{
			name: "missing local_dest",
			mutate: func(a *cc.Action) {
				delete(a.Attributes, "local_dest")
			},
			want: "action attributes do not include a local_dest",
		},
		{
			name: "bad save_to_remote",
			mutate: func(a *cc.Action) {
				a.Attributes["save_to_remote"] = "maybe"
			},
			want: "could not parse save_to_remote to bool",
		},
		{
			name: "save_to_remote without remote_dest",
			mutate: func(a *cc.Action) {
				delete(a.Attributes, "remote_dest")
			},
			want:    "user requested to save tmp file remotely but provided no output destination name",
			needSrc: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			modelDir := t.TempDir()
			setModelDir(t, modelDir)
			if tc.needSrc {
				// Run() creates the temp file before checking remote_dest, so
				// the source must exist for the flow to reach that check.
				copyFile(t, filepath.Join(crtSrcDir, "src.hdf"), filepath.Join(modelDir, "src.hdf"))
			}

			payload := loadCrtPayload(t)
			action := payload.Actions[0]
			tc.mutate(&action)
			payload.Actions[0] = action

			pm := &cc.PluginManager{Payload: payload}
			pm.IOManager.SetParent(&pm.IOManager)
			for i := range pm.Actions {
				pm.Actions[i].IOManager.SetParent(&pm.IOManager)
			}

			runner := CreateRasTmpAction{
				ActionRunnerBase: cc.ActionRunnerBase{
					ActionName:    "create-ras-tmp",
					Action:        pm.Actions[0],
					PluginManager: pm,
				},
			}
			err := runner.Run()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to contain %q", err.Error(), tc.want)
			}
		})
	}
}
