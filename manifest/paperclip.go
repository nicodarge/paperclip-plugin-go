package manifest

import (
	"fmt"
	"strings"
)

// This file mirrors pluginManifestV1Schema and what it is built from in packages/shared/src/validators/plugin.ts
// and packages/shared/src/constants.ts of github.com/paperclipai/paperclip at the tag v2026.1117.0 (commit
// c0f132898d2a2677312d8c72096187b27a3d9a38), the release @paperclipai/shared 2026.1117.0 is published from and the one
// the host runs. Messages are zod 4.6.7's, the version that package resolved to when the golden file was recorded.
//
// Only the fields of Manifest are encoded. A top-level field of the schema that is not encoded
// (jobs, tools, agentLifecycle, workspaceProvider, resourceLifecycle, aiConnectionRouter, and the rest) is refused by
// the manifest shape as "Not covered by this validator". The optional fields that release added to an environment
// driver (skillKeys, requiresAgent, supportsTasks, freshWorkspaceVersion, creationOperationVersion, warmTaskVersion,
// defaultAcquireTimeoutMs) are not encoded either: the strict driver shape refuses them as unrecognized keys.
//
// The host's validateManifestCapabilities, which checks the capabilities against what the manifest declares at
// install time, is a separate check this does not reproduce.

// pluginCategories is PLUGIN_CATEGORIES.
var pluginCategories = []string{
	"connector",
	"workspace",
	"automation",
	"ui",
}

// pluginCapabilities is PLUGIN_CAPABILITIES.
var pluginCapabilities = []string{
	"ai.connections.route",
	"companies.read",
	"projects.read",
	"projects.instance-secrets",
	"projects.git-credentials",
	"project.workspaces.read",
	"execution.workspaces.read",
	"workspaces.manage",
	"issues.read",
	"issue.relations.read",
	"issue.subtree.read",
	"issue.comments.read",
	"issue.interactions.read",
	"issue.attachments.read",
	"approvals.read",
	"issue.documents.read",
	"agents.read",
	"agents.lifecycle.manage",
	"goals.read",
	"goals.create",
	"goals.update",
	"activity.read",
	"costs.read",
	"issues.orchestration.read",
	"access.members.read",
	"access.invites.read",
	"authorization.grants.read",
	"authorization.policies.read",
	"authorization.audit.read",
	"database.namespace.read",
	"issues.create",
	"issues.update",
	"issue.relations.write",
	"issues.checkout",
	"issues.wakeup",
	"issue.comments.create",
	"issue.comments.create_human_attributed",
	"issue.interactions.create",
	"issue.interactions.respond",
	"approvals.respond",
	"issue.documents.write",
	"projects.managed",
	"routines.managed",
	"skills.managed",
	"agents.pause",
	"agents.resume",
	"agents.invoke",
	"agents.managed",
	"access.members.write",
	"access.invites.write",
	"authorization.grants.write",
	"authorization.policies.write",
	"agent.sessions.create",
	"agent.sessions.list",
	"agent.sessions.send",
	"agent.sessions.close",
	"activity.log.write",
	"metrics.write",
	"telemetry.track",
	"database.namespace.migrate",
	"database.namespace.write",
	"external.objects.detect",
	"external.objects.read",
	"external.objects.write",
	"external.objects.refresh",
	"plugin.state.read",
	"plugin.state.write",
	"events.subscribe",
	"events.emit",
	"jobs.schedule",
	"webhooks.receive",
	"api.routes.register",
	"http.outbound",
	"secrets.read-ref",
	"environment.drivers.register",
	"local.folders",
	"agent.tools.register",
	"instance.settings.register",
	"ui.sidebar.register",
	"ui.page.register",
	"ui.detailTab.register",
	"ui.dashboardWidget.register",
	"ui.commentAnnotation.register",
	"ui.action.register",
}

const (
	semverPattern = `^\d+\.\d+\.\d+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`

	driverCapability = "environment.drivers.register"
)

// jsonSchema is jsonSchemaSchema: an object that is empty or names a type, a $ref or a composition keyword.
func jsonSchema() schema {
	const message = "Must be a valid JSON Schema object (requires at least a 'type', '$ref', or composition keyword)"
	return func(value any, present bool) []issue {
		o, ok := value.(*object)
		if !ok {
			return invalidType("record", value, present)
		}
		if len(o.keys) == 0 {
			return nil
		}
		if _, isString := o.values["type"].(string); isString {
			return nil
		}
		for _, key := range []string{"$ref", "oneOf", "anyOf", "allOf"} {
			if _, declared := o.get(key); declared {
				return nil
			}
		}
		return []issue{{message: message}}
	}
}

// templateConfigBinding is pluginEnvironmentTemplateConfigBindingSchema.
func templateConfigBinding() schema {
	configField := str(
		nonEmpty(),
		maxLength(100),
		matches(
			`^[A-Za-z_][A-Za-z0-9_-]*$`,
			"Template config binding fields must be top-level config keys using letters, digits, underscores, or hyphens",
		),
		notEqual("provider", "Template config binding must not replace the sandbox provider key"),
	)
	return shape{
		fields: []field{
			{"field", configField},
			{"unsetFields", optional(array(configField, -1, 20))},
		},
		unknown: unrecognized,
		refine: func(o *object) []issue {
			set, _ := o.values["field"].(string)
			unset, _ := o.values["unsetFields"].([]any)
			var issues []issue
			seen := map[string]bool{}
			for i, item := range unset {
				name, _ := item.(string)
				if name == set {
					issues = append(issues, issue{path: []any{"unsetFields", i}, message: "Template config binding cannot unset the same field it sets"})
				}
				if seen[name] {
					issues = append(issues, issue{path: []any{"unsetFields", i}, message: "Template config binding unsetFields must be unique"})
				}
				seen[name] = true
			}
			return issues
		},
	}.schema()
}

// sandboxCapabilities is sandboxProviderCapabilitiesSchema.
func sandboxCapabilities() schema {
	names := []string{
		"reusableLeases", "nativeSyncIn", "nativeSyncOut", "persistentProcessSessions", "independentControlCommands",
		"incrementalSessionOutput", "concurrentSyncOperations", "duplexCommandStream", "runnerWebSocketIngress",
	}
	fields := make([]field, len(names))
	for i, name := range names {
		fields[i] = field{name, optional(boolean())}
	}
	return shape{fields: fields, unknown: unrecognized}.schema()
}

// environmentDriver is pluginEnvironmentDriverDeclarationSchema.
func environmentDriver() schema {
	shortStrings := func(maxItems int, maxLen int) schema {
		return array(str(nonEmpty(), maxLength(maxLen)), -1, maxItems)
	}
	return shape{
		fields: []field{
			{"driverKey", str(nonEmpty(), matches(
				`^[a-z0-9][a-z0-9._-]*$`,
				"Environment driver key must start with a lowercase alphanumeric and contain only lowercase letters, digits, dots, hyphens, or underscores",
			))},
			{"kind", optional(oneOf([]string{"environment_driver", "sandbox_provider"}))},
			{"displayName", str(nonEmpty(), maxLength(100))},
			{"description", optional(str(maxLength(500)))},
			{"supportsReusableLeases", optional(boolean())},
			{"sandboxCapabilities", optional(sandboxCapabilities())},
			{"supportsInteractiveSetup", optional(boolean())},
			{"interactiveSetupConnectionTypes", optional(shortStrings(10, 100))},
			{"supportsTemplateCapture", optional(boolean())},
			{"templateRefKind", optional(str(nonEmpty(), maxLength(100)))},
			{"templateConfigBinding", optional(templateConfigBinding())},
			{"templateIdentityPaths", optional(shortStrings(20, 200))},
			{"supportsTemplateDelete", optional(boolean())},
			{"supportsLoginPty", optional(boolean())},
			{"supportsSetupTokenLogin", optional(boolean())},
			{"configSchema", jsonSchema()},
		},
		unknown: unrecognized,
		refine: func(o *object) []issue {
			canonical, hasCanonical := o.get("supportsLoginPty")
			alias, hasAlias := o.get("supportsSetupTokenLogin")
			if hasCanonical && hasAlias && canonical != alias {
				return []issue{{
					path:    []any{"supportsLoginPty"},
					message: "supportsSetupTokenLogin is a deprecated alias for supportsLoginPty; the two flags must not carry different values",
				}}
			}
			return nil
		},
	}.schema()
}

func stringItems(o *object, key string) []string {
	items, _ := o.values[key].([]any)
	out := make([]string, len(items))
	for i, item := range items {
		out[i], _ = item.(string)
	}
	return out
}

// duplicates is the distinct values met a second time, in the order they are, as the schema lists them.
func duplicates(values []string) []string {
	var out []string
	seen := map[string]bool{}
	listed := map[string]bool{}
	for _, value := range values {
		if seen[value] && !listed[value] {
			out = append(out, value)
			listed[value] = true
		}
		seen[value] = true
	}
	return out
}

// manifestRefine is the superRefine of pluginManifestV1Schema, for the fields encoded here.
func manifestRefine(o *object) []issue {
	var issues []issue
	host, _ := o.values["minimumHostVersion"].(string)
	legacy, _ := o.values["minimumPaperclipVersion"].(string)
	if host != "" && legacy != "" && host != legacy {
		issues = append(issues, issue{
			path:    []any{"minimumHostVersion"},
			message: "minimumHostVersion and minimumPaperclipVersion must match when both are declared",
		})
	}
	drivers, _ := o.values["environmentDrivers"].([]any)
	if len(drivers) > 0 {
		declared := false
		for _, capability := range stringItems(o, "capabilities") {
			declared = declared || capability == driverCapability
		}
		if !declared {
			issues = append(issues, issue{
				path:    []any{"capabilities"},
				message: "Capability '" + driverCapability + "' is required when environmentDrivers are declared",
			})
		}
		keys := make([]string, len(drivers))
		for i, driver := range drivers {
			keys[i], _ = driver.(*object).values["driverKey"].(string)
		}
		if repeated := duplicates(keys); len(repeated) > 0 {
			issues = append(issues, issue{
				path:    []any{"environmentDrivers"},
				message: "Duplicate environment driver keys: " + strings.Join(repeated, ", "),
			})
		}
	}
	return issues
}

// manifestSchema is pluginManifestV1Schema.
func manifestSchema() schema {
	semver := func(message string) schema {
		return optional(str(matches(semverPattern, message)))
	}
	return shape{
		fields: []field{
			{"id", str(nonEmpty(), matches(
				`^[a-z0-9][a-z0-9._-]*$`,
				"Plugin id must start with a lowercase alphanumeric and contain only lowercase letters, digits, dots, hyphens, or underscores",
			))},
			{"apiVersion", literalOne()},
			{"version", str(nonEmpty(), matches(semverPattern, "Version must follow semver (e.g. 1.0.0 or 1.0.0-beta.1)"))},
			{"displayName", str(nonEmpty(), maxLength(100))},
			{"description", str(nonEmpty(), maxLength(500))},
			{"author", str(nonEmpty(), maxLength(200))},
			{"categories", array(oneOf(pluginCategories), 1, -1)},
			{"minimumHostVersion", semver("minimumHostVersion must follow semver (e.g. 1.0.0)")},
			{"minimumPaperclipVersion", semver("minimumPaperclipVersion must follow semver (e.g. 1.0.0)")},
			{"capabilities", array(oneOf(pluginCapabilities), 1, -1)},
			{"entrypoints", shape{fields: []field{
				{"worker", str(nonEmpty())},
				{"ui", optional(str(nonEmpty()))},
			}}.schema()},
			{"instanceConfigSchema", optional(jsonSchema())},
			{"environmentDrivers", optional(array(environmentDriver(), -1, -1))},
		},
		unknown: func(keys []string) string {
			quoted := make([]string, len(keys))
			for i, key := range keys {
				quoted[i] = quote(key)
			}
			return fmt.Sprintf("Not covered by this validator: %s. Encode the rules of pluginManifestV1Schema for them in paperclip.go before declaring them", strings.Join(quoted, ", "))
		},
		refine: manifestRefine,
	}.schema()
}
