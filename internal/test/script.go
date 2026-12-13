package test

import (
	"os"
	"path/filepath"
	"testing"
)

// WriteScript writes a script to a temporary file and returns its path.
func WriteScript(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.txtar")
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
	return path
}
