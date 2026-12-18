package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func workspaceFixture(t *testing.T, items []protocol.Workspace) (string, *rpcFixture) {
	t.Helper()
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "workspaces.list":
			return protocol.Page[protocol.Workspace]{Items: items}, nil
		case "hosts.list":
			return protocol.Page[protocol.Host]{Items: []protocol.Host{{ID: "host_a", Name: "web"}, {ID: "host_b", Name: "web"}}}, nil
		case "connections.status":
			p := decodeParams[protocol.ListParams](t, r)
			host := "host_a"
			if p.ID == "conn_b" {
				host = "host_b"
			}
			return protocol.Connection{ID: p.ID, HostID: host, State: "ready"}, nil
		case "terminals.list":
			return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{{ID: "term_a", HostID: "host_a"}, {ID: "term_b", HostID: "host_b"}}}, nil
		case "jobs.status":
			return protocol.Job{ID: "job_b", HostID: "host_b", State: "running"}, nil
		case "jobs.list":
			return protocol.Page[protocol.Job]{Items: []protocol.Job{}}, nil
		case "jobs.start":
			return protocol.Job{ID: "job_new", HostID: "host_a", State: "queued"}, nil
		}
		return defaultRPC(r)
	})
	if len(items) > 0 {
		f.workspace = &items[0]
	}
	return dir, f
}

func TestPurgedJobLookupSendsWorkspaceBeforeDisclosure(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "workspaces.list":
			return protocol.Page[protocol.Workspace]{Items: []protocol.Workspace{{ID: "ws_a", Name: "A", HostIDs: []string{"host_a"}}}}, nil
		case "jobs.status":
			p := decodeParams[protocol.ListParams](t, r)
			if p.WorkspaceID != "ws_a" {
				t.Errorf("missing workspace scope: %+v", p)
			}
			return nil, protocol.Fail("NOT_FOUND", "当前工作区中找不到该任务；请在桌面授权")
		case "jobs.cancel", "jobs.wait", "jobs.output":
			t.Errorf("scope rejected task reached %s", r.Method)
		}
		return defaultRPC(r)
	})
	f.workspace = &protocol.Workspace{ID: "ws_a", Name: "A", HostIDs: []string{"host_a"}}
	for _, flags := range [][]string{{}, {"--wait"}, {"--cancel"}, {"--raw"}} {
		args := append([]string{"job", "purged-outside", "--workspace", "A"}, flags...)
		_, meta := invoke(t, dir, "", 6, args...)
		if strings.Contains(meta, "JOB_PURGED") || !strings.Contains(meta, "check access in Desktop") {
			t.Fatal("disclosed tombstone before scope check", meta)
		}
	}
}

func TestWorkspaceUsesDesktopGrantDespiteFlagsEnvironmentAndCwd(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "project")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	items := []protocol.Workspace{{ID: "ws_a", Name: "A", LocalPath: parent, HostIDs: []string{"host_a"}}, {ID: "ws_b", Name: "B", LocalPath: child, HostIDs: []string{"host_b"}}}
	dir, f := workspaceFixture(t, items)
	f.workspace = &items[1]
	t.Chdir(child)
	assertHost := func(args ...string) {
		t.Helper()
		out, _ := invoke(t, dir, "", 0, args...)
		var rows []hostRow
		if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || rows[0].ID != "host_b" {
			t.Fatalf("wrong project: %s %v", out, err)
		}
	}
	assertHost("ls", "--json")
	assertHost("ls", "--all", "--json")
	assertHost("ls", "--workspace", "B", "--json")
	invoke(t, dir, "", 3, "ls", "--workspace", "A")
	t.Setenv("WINGSH_WORKSPACE", "A")
	invoke(t, dir, "", 3, "ls")
	assertHost("ls", "--all", "--json")
	t.Setenv("WINGSH_WORKSPACE", "")
	t.Chdir(parent)
	assertHost("ls", "--json")
	invoke(t, dir, "", 3, "run", "host_a", "true", "--async", "--all")
	invoke(t, dir, "", 2, "ls", "--workspace", "A", "--all")
}

func TestWorkspaceRejectsAllResourceTargetFormsWithoutMutation(t *testing.T) {
	items := []protocol.Workspace{{ID: "ws_a", Name: "A", HostIDs: []string{"host_a"}}}
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
	}{
		{"host ID", []string{"run", "host_b", "true", "--async"}, nil},
		{"explicit connection", []string{"run", "true", "--connection", "conn_b", "--async"}, nil},
		{"connection environment", []string{"connect"}, map[string]string{"WINGSH_CONNECTION": "conn_b"}},
		{"host environment", []string{"run", "true", "--async"}, map[string]string{"WINGSH_HOST": "host_b"}},
		{"saved connection", []string{"connect"}, nil},
		{"disconnect connection", []string{"disconnect", "conn_b"}, nil},
		{"terminal open", []string{"term", "open", "--connection", "conn_b"}, nil},
		{"terminal use", []string{"term", "use", "term_b", "lease_b"}, nil},
		{"terminal send saved", []string{"term", "send", "--line", "true"}, nil},
		{"terminal send explicit", []string{"term", "send", "--id", "term_b", "--input-lease", "lease_b", "--line", "true"}, nil},
		{"terminal screen", []string{"term", "screen", "--id", "term_b"}, nil},
		{"terminal close", []string{"term", "close"}, nil},
		{"job read", []string{"job", "job_b"}, nil},
		{"job wait", []string{"job", "job_b", "--wait"}, nil},
		{"job cancel", []string{"job", "job_b", "--cancel"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, f := workspaceFixture(t, items)
			c := &cli{dir: dir, session: "default"}
			original := sessionContext{Host: "host_b", Connection: "conn_b", Terminal: "term_b", InputLease: "lease_b"}
			if err := c.saveSession(original); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(c.sessionPath())
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			args := append([]string{"--workspace", "A"}, tc.args...)
			_, meta := invoke(t, dir, "", 3, args...)
			if !strings.Contains(meta, "Desktop approval") || !strings.Contains(meta, "Workspace A") {
				t.Fatal(meta)
			}
			after, _ := os.ReadFile(c.sessionPath())
			if string(before) != string(after) {
				t.Fatal("scope rejection changed saved session")
			}
			for _, r := range f.requests {
				switch r.Method {
				case "connections.open", "connections.close", "jobs.start", "jobs.wait", "jobs.cancel", "jobs.output", "terminals.open", "terminals.read", "terminals.write", "terminals.close":
					t.Fatalf("out-of-scope RPC: %s", r.Method)
				}
			}
		})
	}
}

func TestWorkspaceListFiltersAndServerPagination(t *testing.T) {
	dir, f := workspaceFixture(t, []protocol.Workspace{{ID: "ws_a", Name: "A", HostIDs: []string{"host_a"}}})
	invoke(t, dir, "", 0, "jobs", "--workspace", "A", "--limit", "2", "--page-token", "opaque")
	var found bool
	for _, r := range f.requests {
		if r.Method == "jobs.list" {
			p := decodeParams[protocol.ListParams](t, r)
			if p.WorkspaceID != "ws_a" || p.Limit != 2 || p.PageToken != "opaque" {
				t.Fatalf("scope/pagination lost: %+v", p)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("no jobs request")
	}
	out, _ := invoke(t, dir, "", 0, "term", "ls", "--workspace", "A", "--json")
	var terms []protocol.TerminalView
	if err := json.Unmarshal([]byte(out), &terms); err != nil || len(terms) != 1 || terms[0].ID != "term_a" {
		t.Fatal(out, err)
	}
	invoke(t, dir, "", 3, "jobs", "--workspace", "A", "--host", "host_b")
}

func TestWorkspaceAllKeepsGrantAndDeletedCwdFails(t *testing.T) {
	dir, f := workspaceFixture(t, nil)
	t.Setenv("WINGSH_WORKSPACE", "missing")
	invoke(t, dir, "", 0, "ls", "--all")
	for _, r := range f.requests {
		if r.Method == "workspaces.list" {
			t.Fatal("--all consulted workspace environment")
		}
	}
	os.Unsetenv("WINGSH_WORKSPACE")
	cwd := filepath.Join(t.TempDir(), "deleted")
	if err := os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	if err := os.Remove(cwd); err != nil {
		t.Skip("platform does not allow removing cwd")
	}
	_, meta := invoke(t, dir, "", 70, "ls")
	if !strings.Contains(meta, "workspace directory") {
		t.Fatal("cwd error silently ignored", meta)
	}
}

func TestWorkspaceCrossScopeExplicitAllIsDeniedAndPreservesLease(t *testing.T) {
	dir, _ := workspaceFixture(t, []protocol.Workspace{{ID: "ws_a", Name: "A", HostIDs: []string{"host_a"}}})
	c := &cli{dir: dir, session: "default"}
	saved := sessionContext{Host: "host_b", Connection: "conn_b", Terminal: "term_b", InputLease: "lease_b"}
	if err := c.saveSession(saved); err != nil {
		t.Fatal(err)
	}
	invoke(t, dir, "", 3, "run", "true", "--connection", "conn_b", "--async", "--all")
	after, err := c.loadSession()
	if err != nil || !reflect.DeepEqual(saved, after) {
		t.Fatal(after, err)
	}
}

func TestWorkspacePendingAuthorizationContinuesOriginalCommandOnce(t *testing.T) {
	dir, f := fixture(t, defaultRPC)
	polls := 0
	f.resolveAccess = func(protocol.Request) (any, *protocol.Error) {
		polls++
		if polls == 1 {
			return protocol.WorkspaceAccessResult{State: "pending"}, nil
		}
		return protocol.WorkspaceAccessResult{State: "approved", Workspace: f.workspace}, nil
	}
	_, meta := invoke(t, dir, "", 0, "ls", "--caller", "codex")
	if strings.Count(meta, "wait_for=workspace_approval") != 1 || !strings.Contains(meta, "Waiting for WingSH Desktop approval") {
		t.Fatal(meta)
	}
	calls := 0
	token := ""
	for _, req := range f.requests {
		if token == "" {
			token = req.SessionToken
		}
		if req.SessionToken != token {
			t.Fatal("changed session during authorization")
		}
		if req.Method == "hosts.list" {
			calls++
		}
	}
	if polls != 2 || calls != 1 {
		t.Fatalf("polls=%d host reads=%d", polls, calls)
	}
}

func TestWorkspaceRejectedAuthorizationDoesNotSubmitCommand(t *testing.T) {
	dir, f := fixture(t, defaultRPC)
	f.resolveAccess = func(protocol.Request) (any, *protocol.Error) {
		return nil, protocol.Fail("PERMISSION_DENIED", "用户拒绝项目授权")
	}
	invoke(t, dir, "", 3, "run", "测试机", "printf should-not-run")
	for _, req := range f.requests {
		if req.Method != "workspaces.resolve" {
			t.Fatal("command continued after rejection", req.Method)
		}
	}
}
