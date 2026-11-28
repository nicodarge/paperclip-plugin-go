package manifest

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func valid() Manifest {
	return Manifest{
		ID:           "example.plugin",
		APIVersion:   1,
		Version:      "1.2.3",
		DisplayName:  "Example",
		Description:  "An example plugin.",
		Author:       "example",
		Categories:   []string{"automation"},
		Capabilities: []string{"events.subscribe"},
		Entrypoints:  Entrypoints{Worker: goldenWorker},
	}
}

func TestAManifestOfTheTypesPassesTheSchema(t *testing.T) {
	m := valid()
	m.MinimumHostVersion = "1.0.0"
	m.InstanceConfigSchema = map[string]any{"type": "object"}
	m.Capabilities = append(m.Capabilities, "environment.drivers.register")
	m.EnvironmentDrivers = []EnvironmentDriver{{
		DriverKey:              "docker",
		Kind:                   "sandbox_provider",
		DisplayName:            "Docker",
		SupportsReusableLeases: new(false),
		SandboxCapabilities:    &SandboxCapabilities{ReusableLeases: new(false)},
		TemplateConfigBinding:  &TemplateConfigBinding{Field: "image", UnsetFields: []string{"tag"}},
		ConfigSchema:           map[string]any{"type": "object"},
	}}
	issues, err := Validate(m)
	if err != nil || len(issues) != 0 {
		t.Fatalf("Validate = %v, %v, want no issue", issues, err)
	}
}

func TestValidateReportsWhatTheSchemaRefuses(t *testing.T) {
	m := valid()
	m.ID = "Example"
	m.Categories = []string{"nope"}
	m.EnvironmentDrivers = []EnvironmentDriver{{DriverKey: "a", DisplayName: "A", ConfigSchema: map[string]any{"type": "object"}}}
	issues, err := Validate(m)
	if err != nil {
		t.Fatal(err)
	}
	want := []Issue{
		{Path: []any{"id"}, Message: "Plugin id must start with a lowercase alphanumeric and contain only lowercase letters, digits, dots, hyphens, or underscores"},
		{Path: []any{"categories", 0}, Message: `Invalid option: expected one of "connector"|"workspace"|"automation"|"ui"`},
	}
	if !reflect.DeepEqual(issues, want) {
		t.Fatalf("issues = %v, want %v", issues, want)
	}
	if _, err = Validate(Manifest{InstanceConfigSchema: map[string]any{"type": make(chan int)}}); err == nil {
		t.Fatal("a manifest that cannot be encoded is not an error")
	}
}

func TestValidateRequiresTheDriverCapabilityAndRejectsAnUnknownMember(t *testing.T) {
	m := valid()
	m.EnvironmentDrivers = []EnvironmentDriver{{DriverKey: "a", DisplayName: "A", ConfigSchema: map[string]any{}}}
	issues, err := Validate(m)
	if err != nil || len(issues) != 1 || issues[0].Path[0] != "capabilities" {
		t.Fatalf("Validate = %v, %v, want the missing driver capability", issues, err)
	}
	issues, err = ValidateJSON([]byte(`{"somethingElse":1}`))
	if err != nil {
		t.Fatal(err)
	}
	var covered bool
	for _, found := range issues {
		covered = covered || strings.Contains(found.Message, "Not covered by this validator")
	}
	if !covered {
		t.Fatalf("issues = %v, want one that says the member is not covered", issues)
	}
}

func TestRefusesWhatItDoesNotEncode(t *testing.T) {
	base := `{"id":"a.b","apiVersion":1,"version":"1.2.3","displayName":"d","description":"d","author":"a","categories":["ui"],"capabilities":["events.subscribe"],"entrypoints":{"worker":"./dist/worker.js"}`
	for name, extra := range map[string]string{
		"a field of Paperclip's schema": `,"jobs":[{"jobKey":"a","displayName":"A"}]`,
		"a field of nobody's schema":    `,"somethingElse":1`,
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if status := run([]byte(base+extra+"}"), goldenWorker, &stdout, &stderr); status != 1 {
				t.Fatalf("status = %d, want 1\nstdout:\n%s\nstderr:\n%s", status, stdout.String(), stderr.String())
			}
			if !strings.Contains(stderr.String(), "Not covered by this validator") {
				t.Errorf("stderr does not say the field is not covered:\n%s", stderr.String())
			}
		})
	}
	var stdout, stderr bytes.Buffer
	if status := run([]byte(base+"}"), goldenWorker, &stdout, &stderr); status != 0 {
		t.Fatalf("the manifest without the extra field: status = %d, want 0\nstderr:\n%s", status, stderr.String())
	}
}

func TestRefusesAManifestThatIsNotAJSONObject(t *testing.T) {
	for _, manifest := range []string{"", "{", "[]", `"x"`, "null", "{} {}"} {
		var stdout, stderr bytes.Buffer
		if status := run([]byte(manifest), goldenWorker, &stdout, &stderr); status != 1 || stdout.Len() != 0 {
			t.Errorf("run(%q) = %d with stdout %q, want 1 and no stdout", manifest, status, stdout.String())
		}
		if issues, err := ValidateJSON([]byte(manifest)); err == nil {
			t.Errorf("ValidateJSON(%q) = %v, want an error", manifest, issues)
		}
	}
}

func TestWorkerOf(t *testing.T) {
	worker, err := WorkerOf([]byte(`{"name":"x","paperclipPlugin":{"manifest":"./dist/manifest.js","worker":"./dist/worker.js"}}`))
	if err != nil || worker != goldenWorker {
		t.Fatalf("WorkerOf = %q, %v, want %q", worker, err, goldenWorker)
	}
	for _, packageJSON := range []string{"", "[]", `{}`, `{"paperclipPlugin":{}}`, `{"paperclipPlugin":{"worker":1}}`, `{"paperclipPlugin":[]}`} {
		if worker, err = WorkerOf([]byte(packageJSON)); err == nil {
			t.Errorf("WorkerOf(%q) = %q, want an error", packageJSON, worker)
		}
	}
}

func TestWriteModuleWritesTheDefaultExport(t *testing.T) {
	m := valid()
	m.Description = "Reads <a> & <b>."
	var out bytes.Buffer
	if err := WriteModule(&out, m); err != nil {
		t.Fatal(err)
	}
	const prefix = "export default "
	text := out.String()
	if !strings.HasPrefix(text, prefix) || !strings.HasSuffix(text, "};\n") || strings.HasSuffix(text, "\n;\n") {
		t.Fatalf("module = %q, want %q, the JSON, then \";\\n\"", text, prefix)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(text, prefix), ";\n")
	if !strings.Contains(body, "<a> & <b>") {
		t.Errorf("the JSON escapes HTML:\n%s", body)
	}
	var decoded Manifest
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("what follows the prefix is not the manifest as JSON: %v\n%s", err, body)
	}
	if !reflect.DeepEqual(decoded, m) {
		t.Errorf("decoded = %+v, want %+v", decoded, m)
	}
}

func TestWriteModuleWritesNothingWhenTheManifestCannotBeEncoded(t *testing.T) {
	var out bytes.Buffer
	m := valid()
	m.InstanceConfigSchema = map[string]any{"type": make(chan int)}
	if err := WriteModule(&out, m); err == nil || out.Len() != 0 {
		t.Fatalf("WriteModule = %v, wrote %q, want an error and nothing written", err, out.String())
	}
}

func TestOptionalBooleansKeepFalseAndOmitAbsent(t *testing.T) {
	data, err := json.Marshal(EnvironmentDriver{DriverKey: "a", SupportsReusableLeases: new(false), SandboxCapabilities: &SandboxCapabilities{ReusableLeases: new(false)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"supportsReusableLeases":false`, `"sandboxCapabilities":{"reusableLeases":false}`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%s does not contain %s", data, want)
		}
	}
	if strings.Contains(string(data), "supportsLoginPty") || strings.Contains(string(data), "nativeSyncIn") {
		t.Errorf("%s holds a member that was not set", data)
	}
}
