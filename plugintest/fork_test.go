//go:build linux

package plugintest

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nicodarge/paperclip-plugin-go/rpc"
)

const helperEnv = "PLUGINTEST_HELPER"

// The tests fork this test binary as the "node" of the host, which then plays a worker: no JavaScript is needed to test
// what Fork sets up around it.
func TestMain(m *testing.M) {
	if os.Getenv(helperEnv) == "1" {
		os.Exit(helperWorker())
	}
	os.Exit(m.Run())
}

// helperWorker answers env with what the host set up, ask with the host's answer to a request of its own and exit with
// the status asked for, and ends when the IPC channel is closed, as a shim does on a disconnect.
func helperWorker() int {
	ipc := os.NewFile(3, "ipc")
	go func() {
		_, _ = io.Copy(io.Discard, ipc)
		os.Exit(0)
	}()
	conn := rpc.NewConn(os.Stdin, os.Stdout)
	reply := func(req rpc.Envelope, result any) {
		resp, err := rpc.NewResult(req.ID(), result)
		if err == nil {
			_ = conn.Send(resp)
		}
	}
	_ = conn.Serve(rpc.Handlers{Request: func(req rpc.Envelope) {
		switch req.Method() {
		case "env":
			reply(req, map[string]string{
				"entrypoint":    os.Args[1],
				"pluginID":      os.Getenv("PAPERCLIP_PLUGIN_ID"),
				"channelFD":     os.Getenv("NODE_CHANNEL_FD"),
				"serialization": os.Getenv("NODE_CHANNEL_SERIALIZATION_MODE"),
				"nodeEnv":       os.Getenv("NODE_ENV"),
				"extra":         os.Getenv("PLUGINTEST_EXTRA"),
				"home":          os.Getenv("HOME"),
			})
		case "ask":
			go func() {
				ask, err := rpc.NewRequest(nil, "host.ping", map[string]int{"n": 1})
				if err != nil {
					return
				}
				resp, err := conn.Call(context.Background(), ask)
				if err != nil {
					return
				}
				reply(req, resp["result"])
			}()
		case "exit":
			reply(req, nil)
			time.AfterFunc(50*time.Millisecond, func() { os.Exit(3) })
		default:
			_ = conn.Send(rpc.NewError(req.ID(), rpc.Errorf(-32601, "no method %s", req.Method())))
		}
	}})
	return 0
}

func helper(extra ...string) Options {
	return Options{
		Entrypoint: "worker.js",
		PluginID:   "example.plugin",
		Node:       os.Args[0],
		Env:        append([]string{helperEnv + "=1"}, extra...),
	}
}

func TestForkGivesTheWorkerTheEnvironmentOfTheHost(t *testing.T) {
	s := Fork(t, helper("PLUGINTEST_EXTRA=1", "PAPERCLIP_PLUGIN_ID=another.plugin"))
	var got map[string]string
	if err := json.Unmarshal(s.Call(t, "env", nil)["result"], &got); err != nil {
		t.Fatal(err)
	}
	entrypoint, err := filepath.Abs("worker.js")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got["entrypoint"]) {
		t.Errorf("entrypoint = %q, want an absolute path", got["entrypoint"])
	}
	want := map[string]string{
		"entrypoint": entrypoint, "pluginID": "example.plugin", "channelFD": "3", "serialization": "json",
		"nodeEnv": "production", "extra": "1", "home": "",
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %q, want %q", key, got[key], value)
		}
	}
}

func TestForkAnswersWhatTheWorkerAsksTheHost(t *testing.T) {
	o := helper()
	o.HostCall = func(req rpc.Envelope) any {
		if req.Method() != "host.ping" {
			return "unexpected"
		}
		return map[string]bool{"pong": true}
	}
	s := Fork(t, o)
	if got := string(s.Call(t, "ask", nil)["result"]); got != `{"pong":true}` {
		t.Fatalf("result = %s", got)
	}
}

func TestForkAnswersNullWithoutAHostCall(t *testing.T) {
	s := Fork(t, helper())
	if got := string(s.Call(t, "ask", nil)["result"]); got != "null" {
		t.Fatalf("result = %s", got)
	}
}

func TestWaitExitReportsTheExitStatus(t *testing.T) {
	s := Fork(t, helper())
	s.Call(t, "exit", nil)
	if status := s.WaitExit(t, 10*time.Second); status != 3 {
		t.Fatalf("status = %d, want 3\nstderr:\n%s", status, s.Stderr())
	}
}

func TestClosingTheIPCChannelEndsTheWorker(t *testing.T) {
	s := Fork(t, helper())
	s.Call(t, "env", nil)
	if err := s.CloseIPC(); err != nil {
		t.Fatal(err)
	}
	if status := s.WaitExit(t, 10*time.Second); status != 0 {
		t.Fatalf("status = %d, want 0\nstderr:\n%s", status, s.Stderr())
	}
}

func TestFindNode(t *testing.T) {
	if node, err := findNode(Options{Node: "/opt/node"}); err != nil || node != "/opt/node" {
		t.Fatalf("findNode with a node = %q, %v", node, err)
	}
	t.Setenv("PATH", t.TempDir())
	if node, err := findNode(Options{}); err == nil {
		t.Fatalf("findNode without node on PATH = %q, %v, want an error", node, err)
	}
}
