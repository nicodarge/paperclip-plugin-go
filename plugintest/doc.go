// Package plugintest runs the JavaScript shim of a Paperclip plugin the way the host runs a worker, for a plugin whose
// entrypoint is a shim that starts a Go binary, and checks that the shim stays a shim. The host's plugin worker manager
// forks the entrypoint with node (server/src/services/plugin-worker-manager.ts, Paperclip v2026.1117.0); Fork does the
// same and serves the host's end of the JSON-RPC stream.
package plugintest
