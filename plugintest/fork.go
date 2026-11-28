//go:build linux

package plugintest

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nicodarge/paperclip-plugin-go/rpc"
)

const (
	// forkTimeout bounds the whole life of a forked shim; its process group is killed after it.
	forkTimeout = 30 * time.Second
	callTimeout = 15 * time.Second
)

// Options describes the shim to fork.
type Options struct {
	// Entrypoint is the shim file node runs, the manifest's entrypoints.worker; a relative path is resolved against the
	// test's working directory, since the worker runs in a directory of its own.
	Entrypoint string
	// PluginID is PAPERCLIP_PLUGIN_ID, the plugin's manifest id.
	PluginID string
	// Node is the interpreter. Empty looks node up on PATH, and a test that finds none is skipped, or fails when the
	// variable named by RequireNodeEnv is "1".
	Node string
	// RequireNodeEnv names the environment variable that turns a missing node into a failure; empty never does.
	RequireNodeEnv string
	// Env is added to the environment the host gives a worker; where it repeats a variable the host sets, the host's
	// value wins.
	Env []string
	// HostCall answers a request the worker sends the host and returns its result; nil answers every one with null.
	HostCall func(req rpc.Envelope) any
}

// Shim is a forked plugin worker and the host's end of its stream.
type Shim struct {
	cmd    *exec.Cmd
	conn   *rpc.Conn
	ipc    *os.File
	stderr *lockedBuffer
	exited chan struct{}
	status int
	answer func(rpc.Envelope) any
}

// lockedBuffer is stderr, written by the process's copier while a test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func findNode(o Options) (string, error) {
	if o.Node != "" {
		return o.Node, nil
	}
	return exec.LookPath("node")
}

// Fork starts the shim as the host's plugin worker manager does: "node <entrypoint>" with stdio ["pipe", "pipe",
// "pipe", "ipc"] and a minimal environment. Node's fork passes the IPC channel as the child's fd 3 and names it in
// NODE_CHANNEL_FD, over a socket pair that speaks one JSON message per line. The shim is killed when the test ends.
func Fork(t testing.TB, o Options) *Shim {
	t.Helper()
	node, err := findNode(o)
	if err != nil {
		if o.RequireNodeEnv != "" && os.Getenv(o.RequireNodeEnv) == "1" {
			t.Fatalf("%s=1 but node is not available: %v", o.RequireNodeEnv, err)
		}
		t.Skipf("node is not available: %v", err)
	}
	entrypoint, err := filepath.Abs(o.Entrypoint)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	host, child := os.NewFile(uintptr(pair[0]), "ipc-host"), os.NewFile(uintptr(pair[1]), "ipc-child")
	// Closes both ends when Start fails; closing a file twice is harmless.
	t.Cleanup(func() { _ = host.Close(); _ = child.Close() })
	s := &Shim{ipc: host, stderr: &lockedBuffer{}, exited: make(chan struct{}), answer: o.HostCall}
	s.cmd = &exec.Cmd{
		Path:        node,
		Args:        []string{node, entrypoint},
		Dir:         t.TempDir(),
		ExtraFiles:  []*os.File{child},
		Stderr:      s.stderr,
		SysProcAttr: &syscall.SysProcAttr{Setpgid: true},
		WaitDelay:   5 * time.Second,
		// exec keeps the last of a repeated variable, so the host's values come after the caller's.
		Env: append(append([]string{}, o.Env...),
			"PATH="+os.Getenv("PATH"),
			"NODE_PATH=",
			"PAPERCLIP_PLUGIN_ID="+o.PluginID,
			"NODE_ENV=production",
			"TZ=UTC",
			"NODE_CHANNEL_FD=3",
			"NODE_CHANNEL_SERIALIZATION_MODE=json",
		),
	}
	stdin, err := s.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := s.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = child.Close()
	s.conn = rpc.NewConn(stdout, stdin)
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = s.conn.Serve(rpc.Handlers{Request: s.answerHostCall})
	}()
	go func() {
		// Wait closes the stdout pipe once the process is gone, so the reader above ends first.
		<-served
		err := s.cmd.Wait()
		var exitErr *exec.ExitError
		switch {
		case err == nil:
			s.status = 0
		case errors.As(err, &exitErr):
			s.status = exitErr.ExitCode()
		default:
			s.status = -1
		}
		close(s.exited)
	}()
	// A shim that fails to end its worker leaves it holding the pipes, so the whole process group is killed.
	killGroup := func() { _ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL) }
	timer := time.AfterFunc(forkTimeout, killGroup)
	t.Cleanup(func() {
		timer.Stop()
		_ = s.ipc.Close()
		killGroup()
		<-s.exited
	})
	return s
}

func (s *Shim) answerHostCall(req rpc.Envelope) {
	var result any
	if s.answer != nil {
		result = s.answer(req)
	}
	if resp, err := rpc.NewResult(req.ID(), result); err == nil {
		_ = s.conn.Send(resp)
	}
}

// Call sends the worker a request as the host does and returns its response; a response that carries an error fails t.
func (s *Shim) Call(t testing.TB, method string, params any) rpc.Envelope {
	t.Helper()
	req, err := rpc.NewRequest(nil, method, params)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	resp, err := s.conn.Call(ctx, req)
	if err != nil {
		t.Fatalf("%s: %v\nstderr:\n%s", method, err, s.stderr.String())
	}
	if failure := resp.Err(); failure != nil {
		t.Fatalf("%s failed: %d %s", method, failure.Code, failure.Message)
	}
	return resp
}

// CloseIPC closes the host's end of the IPC channel, which node reports to the shim as a disconnect.
func (s *Shim) CloseIPC() error { return s.ipc.Close() }

// Stderr is what the shim has written to stderr so far.
func (s *Shim) Stderr() string { return s.stderr.String() }

// WaitExit waits for the shim to exit and returns its exit status, -1 when it did not exit normally; the test fails if
// that takes longer than within.
func (s *Shim) WaitExit(t testing.TB, within time.Duration) int {
	t.Helper()
	select {
	case <-s.exited:
		return s.status
	case <-time.After(within):
		t.Fatalf("the shim did not exit within %s\nstderr:\n%s", within, s.stderr.String())
		return -1
	}
}
