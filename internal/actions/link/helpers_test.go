package actions

import (
	"os"
	"path/filepath"
	"testing"
)

// copyFile copies a local file. Used to stage fixtures into temp dirs.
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

// requireFixture skips the test if the named fixture is not present under dir.
func requireFixture(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if _, err := os.Stat(p); err != nil {
		t.Skipf("fixture %s not found: %v", name, err)
	}
	return p
}
