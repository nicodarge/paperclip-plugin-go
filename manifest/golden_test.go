package manifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
)

const goldenWorker = "./dist/worker.js"

// Versions the golden cases are checked with besides the one the manifest carries.
var extraVersions = []string{"0.0.0-development", "1.2.3"}

type goldenBlock struct {
	Header string  `json:"header"`
	Issues []Issue `json:"issues"`
}

type goldenCase struct {
	Name       string          `json:"name"`
	Manifest   json.RawMessage `json:"manifest"`
	Status     int             `json:"status"`
	StatusOnly bool            `json:"statusOnly"`
	Stdout     string          `json:"stdout"`
	Stderr     []goldenBlock   `json:"stderr"`
}

// run is the check the golden file records: the manifest's worker entrypoint is worker, and the manifest passes the
// schema as it is and with each of the extra versions. It writes one line per check, "ok" to stdout and "FAIL",
// followed by the issues, to stderr, and returns the exit status: 0 when every check passed and 1 otherwise.
func run(manifestJSON []byte, worker string, stdout, stderr io.Writer) int {
	decoded, err := parse(manifestJSON)
	if err != nil {
		say(stderr, "FAIL manifest is not JSON: %v\n", err)
		return 1
	}
	manifest, ok := decoded.(*object)
	if !ok {
		say(stderr, "FAIL manifest is not a JSON object\n")
		return 1
	}
	failed := !reportWorker(manifest, worker, stdout, stderr)
	check := manifestSchema()
	type candidate struct {
		version any
		present bool
	}
	own, hasVersion := manifest.get("version")
	candidates := []candidate{{own, hasVersion}}
	for _, extra := range extraVersions {
		if own != extra {
			candidates = append(candidates, candidate{extra, true})
		}
	}
	for _, c := range candidates {
		label := jsString(c.version, c.present)
		subject := manifest
		if c.present {
			subject = manifest.with("version", c.version)
		}
		issues := reported(check(subject, true))
		if len(issues) == 0 {
			say(stdout, "ok   manifest, version %s\n", label)
			continue
		}
		failed = true
		say(stderr, "FAIL manifest, version %s\n", label)
		encoder := json.NewEncoder(stderr)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		_ = encoder.Encode(issues)
	}
	if failed {
		return 1
	}
	return 0
}

// reportWorker reports whether the manifest's worker entrypoint is the one package.json names.
func reportWorker(manifest *object, worker string, stdout, stderr io.Writer) bool {
	var declared any
	present := false
	if entrypoints, isObject := manifest.values["entrypoints"].(*object); isObject {
		declared, present = entrypoints.get("worker")
	}
	if declared == worker {
		say(stdout, "ok   worker entrypoint %s\n", worker)
		return true
	}
	say(stderr, "FAIL worker entrypoint: the manifest names %s, plugin/package.json names %s\n", jsString(declared, present), worker)
	return false
}

func say(w io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(w, format, args...)
}

// The golden file holds what the JavaScript validator this package replaced printed for each manifest, with the zod
// issues cut down to their path and message. It must be matched to the character: the status, the lines of stdout,
// and every FAIL line with its issues, in order.
func TestMatchesTheOutputOfTheValidatorItReplaced(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Cases []goldenCase `json:"cases"`
	}
	if err = json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden.Cases) == 0 {
		t.Fatal("the golden file holds no case")
	}
	for _, c := range golden.Cases {
		t.Run(c.Name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := run(c.Manifest, goldenWorker, &stdout, &stderr)
			if status != c.Status {
				t.Fatalf("status = %d, want %d\nstdout:\n%s\nstderr:\n%s", status, c.Status, stdout.String(), stderr.String())
			}
			if c.StatusOnly {
				return
			}
			if stdout.String() != c.Stdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), c.Stdout)
			}
			got := splitBlocks(t, stderr.String())
			if !reflect.DeepEqual(got, c.Stderr) {
				gotJSON, _ := json.MarshalIndent(got, "", "  ")
				wantJSON, _ := json.MarshalIndent(c.Stderr, "", "  ")
				t.Errorf("stderr blocks differ\ngot:\n%s\nwant:\n%s", gotJSON, wantJSON)
			}
		})
	}
}

// splitBlocks cuts what run wrote to stderr at each FAIL line, and decodes the issues that follow one.
func splitBlocks(t *testing.T, stderr string) []goldenBlock {
	t.Helper()
	blocks := []goldenBlock{}
	var body []string
	flush := func() {
		if len(blocks) == 0 {
			return
		}
		text := strings.TrimSpace(strings.Join(body, "\n"))
		if text == "" {
			return
		}
		if err := json.Unmarshal([]byte(text), &blocks[len(blocks)-1].Issues); err != nil {
			t.Fatalf("issues of %q are not JSON: %v\n%s", blocks[len(blocks)-1].Header, err, text)
		}
	}
	for _, line := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(line, "FAIL ") {
			flush()
			body = nil
			blocks = append(blocks, goldenBlock{Header: line})
			continue
		}
		body = append(body, line)
	}
	flush()
	return blocks
}
