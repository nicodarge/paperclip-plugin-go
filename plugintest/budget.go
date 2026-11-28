package plugintest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// MaxShimLines is the length AssertShimBudget allows a shim.
const MaxShimLines = 20

// AssertShimBudget fails t unless the shim at path is at most MaxShimLines lines long and starts exactly one process,
// that is, holds exactly one "spawn(": a shim hands everything to a Go binary and does nothing else. The check is on the
// text of the file: a "spawn(" in a comment or a string counts, and a line is whatever a newline ends.
func AssertShimBudget(t testing.TB, path string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	lines := 0
	if source != "" {
		lines = strings.Count(strings.TrimSuffix(source, "\n"), "\n") + 1
	}
	if lines > MaxShimLines {
		t.Errorf("%s is %d lines long, want at most %d", path, lines, MaxShimLines)
	}
	if spawns := strings.Count(source, "spawn("); spawns != 1 {
		t.Errorf("%s holds %d \"spawn(\", want exactly 1", path, spawns)
	}
}
