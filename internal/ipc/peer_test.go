package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/workspacepath"
)

type peerDirectoryHandler struct {
	entered chan struct{}
	release chan struct{}
	result  chan error
}

func (h peerDirectoryHandler) RPC(ctx context.Context, req protocol.Request) protocol.Response {
	if h.entered != nil {
		// Exercise the retained peer identity even after HTTP disconnect has
		// canceled the request; cancellation alone would also reject the request.
		ctx = context.WithoutCancel(ctx)
		close(h.entered)
		<-h.release
	}
	var p protocol.WorkspaceAccessParams
	_ = json.Unmarshal(req.Params, &p)
	directory, err := workspacepath.VerifyDirectory(ctx, p.Directory)
	if h.result != nil {
		h.result <- err
	}
	r := protocol.Response{ProtocolVersion: protocol.Version, RequestID: req.RequestID, OK: err == nil, Data: directory}
	if err != nil {
		r.Data = nil
		code := "WORKSPACE_DIRECTORY_UNVERIFIED"
		if errors.Is(err, workspacepath.ErrDirectoryMismatch) {
			code = "WORKSPACE_DIRECTORY_MISMATCH"
		}
		r.Error = protocol.Fail(code, err.Error())
	}
	return r
}

// Run as a separate process: using the server's own cwd would pass a same-process
// test while missing the entire trust boundary on Unix sockets and Windows pipes.
func TestIPCPeerChild(t *testing.T) {
	mode := os.Getenv("WINGSH_PEER_TEST")
	if mode == "" {
		return
	}
	raw, _ := json.Marshal(protocol.WorkspaceAccessParams{Directory: os.Getenv("WINGSH_PEER_CLAIM")})
	req := protocol.Request{ProtocolVersion: protocol.Version, RequestID: "peer-child", Method: "workspaces.resolve", Params: raw}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if mode == "exit" {
		conn, err := dial(ctx, os.Getenv("WINGSH_PEER_SOCKET"))
		if err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(req)
		r, _ := http.NewRequest("POST", "http://wingsh/rpc", strings.NewReader(string(encoded)))
		if err = r.Write(conn); err != nil {
			t.Fatal(err)
		}
		os.Exit(0)
	}
	result := Call(ctx, os.Getenv("WINGSH_PEER_SOCKET"), req)
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func peerChild(t *testing.T, socket, directory, claimed, mode string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIPCPeerChild$")
	command.Dir = directory
	command.Env = append(os.Environ(), "WINGSH_PEER_TEST="+mode, "WINGSH_PEER_SOCKET="+socket, "WINGSH_PEER_CLAIM="+claimed)
	return command
}

func TestIPCPeerDirectoryComesFromClientProcess(t *testing.T) {
	dir, err := os.MkdirTemp("", "sd-peer-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	s, err := Start(dir, peerDirectoryHandler{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	actual := filepath.Join(t.TempDir(), "项目 with spaces")
	if err = os.Mkdir(actual, 0700); err != nil {
		t.Fatal(err)
	}
	// Match the CLI, including on macOS where /var is a link to /private/var.
	want, err := workspacepath.Normalize(actual)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, claim, code string }{
		{"actual cwd", want, ""},
		{"forged project", t.TempDir(), "WORKSPACE_DIRECTORY_MISMATCH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output, err := peerChild(t, dir, actual, tc.claim, "query").CombinedOutput()
			if err != nil {
				t.Fatalf("child failed: %v %s", err, output)
			}
			var result protocol.Response
			if err = json.Unmarshal(output, &result); err != nil {
				t.Fatalf("invalid response: %v %s", err, output)
			}
			if tc.code != "" {
				if result.OK || result.Error == nil || result.Error.Code != tc.code {
					t.Fatalf("forged directory accepted: %+v", result)
				}
				return
			}
			if !result.OK {
				t.Fatalf("real peer lookup failed: %+v", result.Error)
			}
			if result.Data != want {
				t.Fatal("server cwd substituted for client cwd", result.Data, want)
			}
		})
	}
}

func TestIPCPeerExitCannotGrantDirectory(t *testing.T) {
	dir, err := os.MkdirTemp("", "sd-peer-exit-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	h := peerDirectoryHandler{entered: make(chan struct{}), release: make(chan struct{}), result: make(chan error, 1)}
	s, err := Start(dir, h)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	actual := t.TempDir()
	output, err := peerChild(t, dir, actual, actual, "exit").CombinedOutput()
	if err != nil {
		t.Fatalf("child failed: %v %s", err, output)
	}
	select {
	case <-h.entered:
	case <-time.After(5 * time.Second):
		close(h.release)
		t.Fatal("child request did not reach server")
	}
	close(h.release)
	select {
	case err := <-h.result:
		if !errors.Is(err, workspacepath.ErrDirectoryUnverified) {
			t.Fatal("exited process accepted:", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("peer verification did not finish")
	}
}
