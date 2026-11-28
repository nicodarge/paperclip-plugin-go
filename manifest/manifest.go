// Package manifest holds the manifest of a Paperclip plugin, the check of it against the schema the host validates a
// manifest with at install time (pluginManifestV1Schema), which exists in TypeScript only, so paperclip.go encodes its
// rules, and the module the host loads it from (dist/manifest.js, imported for its default export).
package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Manifest is the plugin manifest, limited to the fields Validate encodes; a field of Paperclip's schema that is not
// here is refused by ValidateJSON as not covered. Optional members are omitted when empty; an optional boolean is a
// pointer, so that false can be told from absent.
type Manifest struct {
	ID                      string              `json:"id"`
	APIVersion              int                 `json:"apiVersion"`
	Version                 string              `json:"version"`
	DisplayName             string              `json:"displayName"`
	Description             string              `json:"description"`
	Author                  string              `json:"author"`
	Categories              []string            `json:"categories"`
	MinimumHostVersion      string              `json:"minimumHostVersion,omitempty"`
	MinimumPaperclipVersion string              `json:"minimumPaperclipVersion,omitempty"`
	Capabilities            []string            `json:"capabilities"`
	Entrypoints             Entrypoints         `json:"entrypoints"`
	InstanceConfigSchema    map[string]any      `json:"instanceConfigSchema,omitempty"`
	EnvironmentDrivers      []EnvironmentDriver `json:"environmentDrivers,omitempty"`
}

// Entrypoints names the files of the plugin the host runs: the worker it forks and, optionally, the UI bundle.
type Entrypoints struct {
	Worker string `json:"worker"`
	UI     string `json:"ui,omitempty"`
}

// EnvironmentDriver is pluginEnvironmentDriverDeclarationSchema, a driver the plugin registers with the host. The
// manifest must then declare the capability environment.drivers.register.
type EnvironmentDriver struct {
	DriverKey                       string                 `json:"driverKey"`
	Kind                            string                 `json:"kind,omitempty"`
	DisplayName                     string                 `json:"displayName"`
	Description                     string                 `json:"description,omitempty"`
	SupportsReusableLeases          *bool                  `json:"supportsReusableLeases,omitempty"`
	SandboxCapabilities             *SandboxCapabilities   `json:"sandboxCapabilities,omitempty"`
	SupportsInteractiveSetup        *bool                  `json:"supportsInteractiveSetup,omitempty"`
	InteractiveSetupConnectionTypes []string               `json:"interactiveSetupConnectionTypes,omitempty"`
	SupportsTemplateCapture         *bool                  `json:"supportsTemplateCapture,omitempty"`
	TemplateRefKind                 string                 `json:"templateRefKind,omitempty"`
	TemplateConfigBinding           *TemplateConfigBinding `json:"templateConfigBinding,omitempty"`
	TemplateIdentityPaths           []string               `json:"templateIdentityPaths,omitempty"`
	SupportsTemplateDelete          *bool                  `json:"supportsTemplateDelete,omitempty"`
	SupportsLoginPty                *bool                  `json:"supportsLoginPty,omitempty"`
	SupportsSetupTokenLogin         *bool                  `json:"supportsSetupTokenLogin,omitempty"`
	ConfigSchema                    map[string]any         `json:"configSchema"`
}

// SandboxCapabilities is sandboxProviderCapabilitiesSchema.
type SandboxCapabilities struct {
	ReusableLeases             *bool `json:"reusableLeases,omitempty"`
	NativeSyncIn               *bool `json:"nativeSyncIn,omitempty"`
	NativeSyncOut              *bool `json:"nativeSyncOut,omitempty"`
	PersistentProcessSessions  *bool `json:"persistentProcessSessions,omitempty"`
	IndependentControlCommands *bool `json:"independentControlCommands,omitempty"`
	IncrementalSessionOutput   *bool `json:"incrementalSessionOutput,omitempty"`
	ConcurrentSyncOperations   *bool `json:"concurrentSyncOperations,omitempty"`
	DuplexCommandStream        *bool `json:"duplexCommandStream,omitempty"`
	RunnerWebSocketIngress     *bool `json:"runnerWebSocketIngress,omitempty"`
}

// TemplateConfigBinding is pluginEnvironmentTemplateConfigBindingSchema.
type TemplateConfigBinding struct {
	Field       string   `json:"field"`
	UnsetFields []string `json:"unsetFields,omitempty"`
}

// Issue is one report of the schema, worded as zod 4 words it, with the path of the member it concerns.
type Issue struct {
	Path    []any  `json:"path"`
	Message string `json:"message"`
}

// Validate checks m against the schema, and returns the issues in the order the host reports them: none when m passes.
// The error is for a manifest that cannot be encoded as JSON.
func Validate(m Manifest) ([]Issue, error) {
	data, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	return ValidateJSON(data)
}

// ValidateJSON checks a manifest given as JSON, which may carry any member, one Manifest has no field for included
// (it is then reported as not covered). The error is for data that is not one JSON object.
func ValidateJSON(data []byte) ([]Issue, error) {
	decoded, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("manifest is not JSON: %w", err)
	}
	manifest, ok := decoded.(*object)
	if !ok {
		return nil, errors.New("manifest is not a JSON object")
	}
	return reported(manifestSchema()(manifest, true)), nil
}

func reported(issues []issue) []Issue {
	if len(issues) == 0 {
		return nil
	}
	out := make([]Issue, len(issues))
	for i, found := range issues {
		out[i] = Issue{Path: append([]any{}, found.path...), Message: found.message}
	}
	return out
}

// WorkerOf is the worker entrypoint that package.json names under paperclipPlugin.
func WorkerOf(packageJSON []byte) (string, error) {
	decoded, err := parse(packageJSON)
	if err != nil {
		return "", err
	}
	root, _ := decoded.(*object)
	if root == nil {
		return "", errors.New("package.json is not a JSON object")
	}
	plugin, _ := root.values["paperclipPlugin"].(*object)
	if plugin == nil {
		return "", errors.New("package.json has no paperclipPlugin object")
	}
	worker, ok := plugin.values["worker"].(string)
	if !ok {
		return "", errors.New("package.json has no paperclipPlugin.worker string")
	}
	return worker, nil
}

// WriteModule writes m as the module the host loads, dist/manifest.js: it imports the file and reads its default
// export, so the output is exactly "export default <the manifest as indented JSON>;" and a newline. Nothing is
// written when m cannot be encoded.
func WriteModule(w io.Writer, m Manifest) error {
	var out bytes.Buffer
	out.WriteString("export default ")
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(m); err != nil {
		return fmt.Errorf("encode manifest: %w", err)
	}
	out.Truncate(out.Len() - 1) // the newline Encode appends
	out.WriteString(";\n")
	_, err := w.Write(out.Bytes())
	return err
}
