# paperclip-plugin-go

A Go implementation of the worker side of the [Paperclip](https://github.com/paperclipai/paperclip) plugin protocol. Paperclip starts a plugin worker as a child process and speaks newline-delimited JSON-RPC 2.0 with it over stdin and stdout; this module is the transport and routing of that worker, in Go, with the standard library only. It is not a port of `startWorkerRpcHost` of `@paperclipai/plugin-sdk`: the worker routes the host's requests to registered handlers or forwards them, and the plugin implements its methods itself, with helpers for the lifecycle (`initialize`, `health`, `shutdown`) and for events.

Paperclip itself publishes no Go SDK.

## Layout

| Path | Content |
| --- | --- |
| `rpc/` | The wire protocol: `Envelope` (a JSON-RPC 2.0 message that keeps every top-level member as raw JSON, so a forwarded message carries members this code does not know), the protocol's error codes, and `Conn`, one NDJSON stream with its own outbound request ids |
| `worker/` | `Worker`: serves the host's requests with registered handlers, forwards the rest, and calls back into the host (state, config, secrets, agents, issues, events, execution log, database, logger) |
| `manifest/` | The plugin manifest (`Manifest` and its parts), `Validate` and `ValidateJSON`, a Go port of the schema the host validates a manifest with at install time (`pluginManifestV1Schema`, which exists in TypeScript only), `WorkerOf`, and `WriteModule`, which writes the `dist/manifest.js` the host imports |
| `plugintest/` | Test helpers for a plugin whose entrypoint is a JavaScript shim that starts a Go binary: `Fork` runs the shim as the host's worker manager does, and `AssertShimBudget` keeps the shim a shim. Linux only; `Fork` needs `node` |
| `tools/<name>/` | One Go module per CI tool (`golangci-lint`, `svu`), pinned in its `go.mod` and verified by its `go.sum` |
| `scripts/install-tools.sh` | Builds the pinned CI tools from `tools/` |

## Protocol version

Written against the Paperclip release the host ran on 2026-11-20 (tag and commit in [`worker/worker.go`](worker/worker.go)): the error codes, method names and message shapes follow `packages/plugins/sdk/src/` of that commit, and the helpers for events, the execution log, the lifecycle and `issues.list` were checked against its `worker-rpc-host.ts` and `server/src/services/`. The conformance run that drives the real Paperclip worker manager against a plugin lives in `gro-bridge`, not here; this repository's tests exercise the worker against an in-process host.

## Usage

```go
import (
    "context"
    "encoding/json"
    "os"

    "github.com/nicodarge/paperclip-plugin-go/worker"
)

func main() {
    w := worker.NewWorker(os.Stdin, os.Stdout)
    w.HandleLifecycle(worker.Lifecycle{
        Initialize: func(ctx context.Context, _ worker.InitializeParams) error {
            return w.Events().Subscribe(ctx, "agent.run.cancelled", nil)
        },
        AfterShutdown: func() { os.Exit(0) },
    })
    w.HandleEvent(func(ctx context.Context, e worker.Event) error {
        w.Logger().Info(ctx, "event "+e.EventType, nil)
        return nil
    })
    w.HandleJob("sync", func(ctx context.Context, _ json.RawMessage) (any, error) {
        var n int
        _, err := w.State().Get(ctx, worker.ScopeKey{ScopeKind: "instance", StateKey: "count"}, &n)
        return n, err
    })
    if err := w.Serve(); err != nil {
        os.Exit(1)
    }
    w.Wait()
}
```

- `HandleLifecycle` answers `initialize` (with the `supportedMethods` the registered handlers add up to, `Worker.SupportedMethods`, and an error on a second call), `health` (ok unless `Lifecycle.Health` says otherwise) and `shutdown`; `Lifecycle.AfterShutdown` runs once the shutdown response is written, and is where a plugin exits, as the SDK does (it must not call `Worker.Wait`).
- `HandleEvent` receives every event the host pushes, as an `onEvent` request or as an `onEvent` notification (handled on its own goroutine, scoped to the invocation the notification carries); `Events().Subscribe` is `ctx.events.on`'s `events.subscribe`. A handler's error is logged to the host, never returned, as in the SDK. Without `HandleEvent`, `onEvent` goes to `Handle` and `ForwardNotification` as before.
- `Worker.ReplyUnserved`, set as `Forward`, answers a request no handler owns as the SDK does for a plugin without the hook: `METHOD_NOT_IMPLEMENTED` for the methods a plugin may leave out, `WORKER_ERROR` ("No data handler registered for key ..." and the like) for `runJob`, `getData`, `performAction` and `executeTool`, success for `onEvent`, `shutdown` and `health`, and `METHOD_NOT_FOUND` for the rest. It differs in three ways: `configChanged` is answered `METHOD_NOT_FOUND`, because the host restarts the worker on `METHOD_NOT_IMPLEMENTED`; `shutdown` does not exit; `initialize` and the idle-sleep methods are `METHOD_NOT_FOUND`, the host calling `prepareIdleSleep` only when `initialize` advertised it.
- `Typed` adapts a function of decoded params to a `Handler` (`INVALID_PARAMS` when the params do not decode, `DecodeParams` is its decoder). `InvocationIDOf` reads the invocation a host message carries, to scope a notification with `WithInvocation`.
- `Execution().Log` is `ctx.execution.log`, an `execute.log` notification the host drops without the invocation `ctx` carries. It sends a chunk as it is, and the host drops one over 1,000,000 characters. `Issues().ListFiltered` is `issues.list` with the SDK's filters (`IssueQuery`; a zero `Limit` or `Offset` is not sent, and no limit means no window); `List` sends only the company, limit and offset.
- `Handle` registers a host-to-worker method and `HandleJob` one scheduled job (a `runJob` call is routed by its `job.jobKey`); each call runs on its own goroutine. A returned `*rpc.Error` is sent as it is, any other error becomes a `WORKER_ERROR` response, and a panic is recovered into one.
- A request no handler owns goes to `Worker.Forward`, and every notification to `Worker.ForwardNotification`, on the reading goroutine and in arrival order; without `Forward` the request is answered `METHOD_NOT_FOUND`. They exist for a plugin that fronts another worker: it owns some methods in Go and relays the others to a child process. `Worker.Host`, `rpc.Conn.WriteRaw` and `rpc.Envelope.With`/`Without` exist for the same router (to relay a line, or one with its id replaced, without re-encoding it).
- Everything that runs on the reading goroutine must not block: `Forward`, `ForwardNotification`, the `Handlers` of `rpc.Conn.Serve` and the reply callback of `rpc.Conn.Request`. Calling `CallHost` or `Conn.Call` synchronously from one deadlocks, because the response can only be read by the goroutine that is waiting. Hand the work to a goroutine.
- `Serve` runs once. When the host closes the stream it settles the calls still waiting with a `WORKER_UNAVAILABLE` error, and refuses later ones the same way. `Worker.Wait` is for after `Serve` has returned.
- `rpc.Conn.KeepPendingOnClose`, set before `Serve`, opts a `Conn` out of that settling: when the stream ends or fails to read, `Serve` returns without settling the pending requests, which stay pending, and later requests are written as before (answered `WORKER_UNAVAILABLE` only if the write fails).
- A worker-to-host call must be made with the `context.Context` the handler received: `CallHost` echoes the invocation id in it, which is how the host resolves the company of the call. A call from a detached context loses that scope.
- `AfterReply` runs a function once the handler's response has been written (a `shutdown` handler that exits needs it).

## Manifest

- `Validate(Manifest)` and `ValidateJSON([]byte)` return the issues of the schema, in the host's order and wording (zod 4), with the path of each. `Manifest` holds only the fields the port encodes; `ValidateJSON` reports any other member of a manifest as `Not covered by this validator`, so a new field needs its rules encoded from the Paperclip source first (`manifest/paperclip.go` names the release and the files it mirrors). An optional boolean is a `*bool`, so that `false` is told from absent.
- The host's own `validateManifestCapabilities`, which checks the capabilities against what the manifest declares at install, is a separate check that is not reproduced.
- `WriteModule(w, m)` writes `export default <the manifest as indented JSON>;` and a newline: the host `import()`s `dist/manifest.js` and reads its default export. A plugin directory is `package.json` (whose `paperclipPlugin.manifest` and `paperclipPlugin.worker` name the two files), `dist/manifest.js` and `dist/worker.js`; `WorkerOf` reads the worker out of `package.json`.
- `manifest/testdata/golden.json` holds what Paperclip's own schema reports for each manifest of its cases. Record a case, or re-record the file for another Paperclip release, from `@paperclipai/shared` and the `zod` it resolves to, never from what the Go code prints.

## Shim tests

`plugintest.Fork(t, plugintest.Options{...})` starts `node <entrypoint>` the way the host's worker manager does (a socket pair on fd 3 named by `NODE_CHANNEL_FD`, a minimal environment, `PAPERCLIP_PLUGIN_ID`) and serves the host's end of the JSON-RPC stream: `Call` sends a request, `HostCall` answers what the worker asks the host, `CloseIPC` is the host disconnecting, `WaitExit` returns the exit status. A test is skipped when `node` is missing, or fails when the variable named by `Options.RequireNodeEnv` is `1`. `AssertShimBudget(t, path)` fails unless the shim is at most `MaxShimLines` lines and holds exactly one `spawn(`.

## Exported API

`go doc github.com/nicodarge/paperclip-plugin-go/rpc`, `.../worker`, `.../manifest` and `.../plugintest` list it.

## Releases

A push to `production` runs `release.yaml`:

1. `svu next --v0` derives the version from the conventional commits since the last tag: `fix:` releases a patch, `feat:` a minor, `feat!:` or a `BREAKING CHANGE:` footer a major, except that while the module is `v0` a breaking change bumps the minor, so a tag never reaches `v1.0.0` by a commit message. Other types (`chore:`, `docs:`, `ci:`, `test:`, `refactor:`) release nothing.
2. The job tags the commit `vX.Y.Z`, pushes the tag and creates the GitHub release with generated notes.

Consumers import the module at a tag: `go get github.com/nicodarge/paperclip-plugin-go@vX.Y.Z`. The workflow uses the job's `GITHUB_TOKEN` only and needs no secret. Never create or move a tag by hand.

## CI

Every workflow runs on GitHub-hosted `ubuntu-latest` runners and holds no secret.

| Workflow | Runs | What |
| --- | --- | --- |
| `ci.yaml` | pull requests | `go vet`, `go test -race ./...` (job `test`) and golangci-lint (job `golangci-lint`) |
| `lint.yaml` | pull requests | The pre-commit linters and guards (`manual` stage) over the whole tree, as a backstop for the commit-stage hooks (job `lint`) |
| `release.yaml` | push to `production` | The release described above |

Renovate (`renovate.json`) bumps the `go` directive of the root `go.mod`, GitHub Actions, the CI tool modules and the pre-commit hooks every Monday and merges patch and minor updates once CI is green. A major, a `0.x` or a prerelease update stays open for a person.

## Development

Install the commit hooks once: `pre-commit install`. They run `gofmt -s -w`, actionlint, yamllint, shellcheck and markdownlint, `golangci-guard` (from `nicodarge/go-tools`) on the golangci-lint configuration and on Go comments, plus whitespace and secret guards. Tests, `go vet` and golangci-lint run in CI only.
