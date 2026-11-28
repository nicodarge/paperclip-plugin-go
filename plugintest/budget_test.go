package plugintest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recorder is a testing.TB that remembers the failures it is given.
type recorder struct {
	testing.TB
	failures []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, strings.TrimSpace(fmt.Sprintf(format, args...)))
}

func shimOf(t *testing.T, source string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "worker.js")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAssertShimBudget(t *testing.T) {
	spawn := "const child = spawn(bin);\n"
	cases := map[string]struct {
		source string
		want   string
	}{
		"one spawn in one line":             {spawn, ""},
		"twenty lines, with no final break": {strings.Repeat("//\n", 19) + "spawn(bin);", ""},
		"twenty lines":                      {strings.Repeat("//\n", 19) + "spawn(bin);\n", ""},
		"twenty-one lines":                  {strings.Repeat("//\n", 20) + "spawn(bin);\n", "21 lines"},
		"no spawn":                          {"process.exit(0);\n", `holds 0 "spawn("`},
		"two spawns":                        {spawn + spawn, `holds 2 "spawn("`},
		"empty":                             {"", `holds 0 "spawn("`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := &recorder{}
			AssertShimBudget(r, shimOf(t, tc.source))
			switch {
			case tc.want == "" && len(r.failures) != 0:
				t.Errorf("failed: %v", r.failures)
			case tc.want != "" && (len(r.failures) != 1 || !strings.Contains(r.failures[0], tc.want)):
				t.Errorf("failures = %v, want one that contains %q", r.failures, tc.want)
			}
		})
	}
}
