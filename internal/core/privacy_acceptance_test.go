package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

func TestPrivacyAcceptanceHumanHandoffNoReplay(t *testing.T) {
	c := securityCore(t)
	term, h := attachTestTerminal(t, c, "auto", false)
	cfg := store.DefaultPrivacy()
	cfg.Mode = "rules"
	cfg.CustomTerms = []string{"FixtureHandoffSecret151"}
	if _, err := c.SaveAppPrivacy(cfg); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("h", 64)
	attached, err := c.TerminalAttach(t.Context(), protocol.TerminalAttachParams{ID: term.view.ID, Mode: "control", Caller: "privacy-test", SessionID: "handoff", SessionToken: token})
	if err != nil || attached.Terminal == nil {
		t.Fatal(err)
	}
	params := protocol.TerminalParams{ID: term.view.ID, SessionToken: token, Caller: "privacy-test", InputLease: attached.Terminal.InputLease, WriteEpoch: attached.Terminal.WriteEpoch}
	read := func() protocol.TerminalRead {
		t.Helper()
		r, err := c.TerminalRead(t.Context(), params, false)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	_ = read()
	alias := c.snapshotPrivacy(h.ID).engine.Text("FixtureHandoffSecret151")
	params.Data = []byte(alias[:len(alias)-4])
	if out, err := c.TerminalInput(params, false); err != nil || out.BufferedBytes == 0 || out.WrittenBytes != 0 {
		t.Fatal("partial alias not buffered", out, err)
	}
	sink := term.stdin.(*privacyInput)
	if sink.Len() != 0 {
		t.Fatal("partial credential was sent")
	}
	if _, err := c.TerminalHumanTakeover(term.view.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TerminalRead(t.Context(), params, false); err == nil {
		t.Fatal("AI read during shielded handoff")
	}
	if _, err := c.TerminalInput(params, false); err == nil {
		t.Fatal("AI wrote during human handoff")
	}
	if _, err := c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, Data: []byte("human-answer\n")}, true); err != nil {
		t.Fatal(err)
	}
	if err := term.model.Append([]byte("HUMAN PRIVATE CONTENT\r\n")); err != nil {
		t.Fatal(err)
	}
	resumed, err := c.TerminalResumeAI(term.view.ID)
	if err != nil {
		t.Fatal(err)
	}
	params.Data = []byte("old-operation\n")
	if _, err := c.TerminalInput(params, false); err == nil {
		t.Fatal("old epoch replayed before reading screen")
	}
	params.WriteEpoch = resumed.WriteEpoch
	screen := read()
	if strings.Contains(strings.Join(screen.Screen.Lines, "\n"), "HUMAN PRIVATE CONTENT") {
		t.Fatal("resuming exposed human-only screen history")
	}
	params.Data = []byte("new-operation\n")
	if _, err := c.TerminalInput(params, false); err != nil {
		t.Fatal("fresh input after observed epoch failed", err)
	}
	if sink.String() != "human-answer\nnew-operation\n" || term.inputTail != "" {
		t.Fatal("old input replayed or new input corrupted", sink.String())
	}
}

func TestPrivacyAcceptanceMultipleProjectsAndHosts(t *testing.T) {
	c := securityCore(t)
	a, b := managedHost(t, c), managedHost(t, c)
	wa, err := c.SaveWorkspace(WorkspaceInput{Name: "project-A", HostIDs: []string{a.ID}})
	if err != nil {
		t.Fatal(err)
	}
	wb, err := c.SaveWorkspace(WorkspaceInput{Name: "project-B", HostIDs: []string{b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.DefaultPrivacy()
	cfg.Mode = "rules"
	cfg.Network = true
	cfg.AllowTerms = []redact.AllowTerm{{Value: "db.fixture.internal", Category: "network", HostID: a.ID}}
	if _, err := c.SaveAppPrivacy(cfg); err != nil {
		t.Fatal(err)
	}
	conns := map[string]string{a.ID: restoreConnection(t, c, a), b.ID: restoreConnection(t, c, b)}
	var wg sync.WaitGroup
	failures := make(chan error, 2)
	for i, h := range []protocol.Host{a, b} {
		wg.Add(1)
		go func(index int, h protocol.Host) {
			defer wg.Done()
			e := c.snapshotPrivacy(h.ID).engine
			plain := fmt.Sprintf("PASSWORD=FixtureProjectSecret%d\nhost=db.fixture.internal\nstatus:200\n", index)
			safe, err := e.Filter(context.Background(), plain)
			if err != nil {
				failures <- err
				return
			}
			if strings.Contains(safe, fmt.Sprintf("FixtureProjectSecret%d", index)) || !strings.Contains(safe, "status:200") {
				failures <- fmt.Errorf("host output lost privacy or diagnosis")
				return
			}
			if strings.Contains(safe, "db.fixture.internal") != (index == 0) {
				failures <- fmt.Errorf("host-scoped allowlist crossed host boundary")
				return
			}
			aliases := lifecycleAlias.FindAllString(safe, -1)
			if len(aliases) == 0 {
				failures <- fmt.Errorf("missing secret alias")
				return
			}
			other := b
			if index == 1 {
				other = a
			}
			if _, _, err := e.Map.Restore(aliases[0], other.ID, 8192); err == nil {
				failures <- fmt.Errorf("secret alias restored to another host")
			}
		}(i, h)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	for _, tc := range []struct {
		host, workspace string
		allowed         bool
	}{{a.ID, wa.ID, true}, {b.ID, wb.ID, true}, {a.ID, wb.ID, false}, {b.ID, wa.ID, false}} {
		err := c.fileScope(tc.host, tc.workspace)
		if (err == nil) != tc.allowed {
			t.Fatal("file project scope mismatch", err)
		}
	}
	for _, h := range []protocol.Host{a, b} {
		r := rpcPrivacy(c, "jobs.start", protocol.StartParams{ConnectionID: conns[h.ID], Script: "true", IdempotencyKey: protocol.ID("scope")})
		if !r.OK {
			t.Fatal(r.Error)
		}
		if _, err := c.Cancel(r.Data.(protocol.Job).ID, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, ws := range []protocol.Workspace{wa, wb} {
		r := rpcPrivacy(c, "jobs.list", protocol.ListParams{WorkspaceID: ws.ID})
		if !r.OK {
			t.Fatal(r.Error)
		}
		items := r.Data.(protocol.Page[protocol.Job]).Items
		if len(items) != 1 || items[0].HostID != ws.HostIDs[0] {
			t.Fatal("job list crossed project scope")
		}
	}

}

func TestPrivacyAcceptancePolicyChangeDuringFileApproval(t *testing.T) {
	for _, change := range []string{"change-rule", "reset-mappings", "restart"} {
		t.Run(change, func(t *testing.T) {
			h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
			h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
			dir, err := filepath.EvalSymlinks(h.remoteHome)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "policy.env")
			original := "PORT=8080\nPASSWORD=FixturePolicySecret153\n"
			if err := os.WriteFile(path, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			if _, _, err := h.remote.ReadEditableFile(t.Context(), path); err != nil {
				if runtime.GOOS == "darwin" && asError(err).Code == "CAPABILITY_UNSUPPORTED" {
					t.Skip("native ACL metadata unsupported; run Linux isolated test")
				}
				t.Fatal(err)
			}
			cfg := store.DefaultPrivacy()
			cfg.Mode = "rules"
			if _, err := h.core.SaveAppPrivacy(cfg); err != nil {
				t.Fatal(err)
			}
			r := rpcPrivacy(h.core, "file.read", protocol.FileParams{ConnectionID: h.connID, Path: path})
			if !r.OK {
				t.Fatal(r.Error)
			}
			page := r.Data.(protocol.FilePage)
			p := protocol.FileParams{ConnectionID: h.connID, Path: path, Text: strings.Replace(page.Text, "8080", "9090", 1), ExpectedSHA256: page.SHA256, IdempotencyKey: "policy-frozen"}
			r = rpcPrivacy(h.core, "file.change.create", p)
			if !r.OK {
				t.Fatal(r.Error)
			}
			pending := r.Data.(protocol.Job)
			if change == "restart" {
				dbDir := h.core.db.Directory()
				if err := h.core.Close(); err != nil {
					t.Fatal(err)
				}
				if err := h.core.db.Close(); err != nil {
					t.Fatal(err)
				}
				cipher, err := credential.Cipher(bytes.Repeat([]byte{9}, 32))
				if err != nil {
					t.Fatal(err)
				}
				db, err := store.Open(dbDir, cipher)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				reopened, err := New(db, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer reopened.Close()
				restoredJob, err := db.Job(pending.ID)
				if err != nil || restoredJob.State != "expired" {
					t.Fatal("restart preserved obsolete pending approval", restoredJob.State, err)
				}
				if _, err := reopened.Approve(pending.ID, pending.ExecutionDigest, true); err == nil {
					t.Fatal("old approval executed after restart")
				}
				if _, err := reopened.restoreFile(page.Text, h.host.ID, protocol.MaxTextFileBytes, false); err == nil {
					t.Fatal("old file aliases survived process restart")
				}
				got, err := os.ReadFile(path)
				if err != nil || string(got) != original {
					t.Fatal("restart wrote a stale file candidate", err)
				}
				return
			}
			if change == "reset-mappings" {
				if err := h.core.replaceMappingsForTest(); err != nil {
					t.Fatal(err)
				}
			} else {
				cfg.CustomTerms = []string{"new-sensitive-term"}
				if _, err := h.core.SaveAppPrivacy(cfg); err != nil {
					t.Fatal(err)
				}
			}
			// Already frozen candidates contain original bytes, never aliases. A new
			// submission after reset must not accept an expired reverse mapping.
			if change == "reset-mappings" {
				p.IdempotencyKey = "expired-new"
				r = rpcPrivacy(h.core, "file.change.create", p)
				if r.OK {
					t.Fatal("expired alias admitted as a new file candidate")
				}
			}
			if done := approveFile(t, h.core, pending); done.State != "succeeded" {
				t.Fatal("frozen approved candidate failed", done)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != strings.Replace(original, "8080", "9090", 1) {
				t.Fatal("policy change corrupted original credential", err)
			}
		})
	}
}

// This executes real git, Python compilation, SQLite migration, an HTTP
// listener and rollback over SSH in test-owned directories. Assertions measure
// machine operability, not an external AI's decision-making success rate.
func TestPrivacyAcceptanceDeploymentWorkflowLoopback(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable for real deployment workflow")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable for real deployment workflow")
	}
	h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	root, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "origin")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "app.py"), []byte("VERSION = 1\nHEALTH = 200\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "app.py"}, {"-c", "user.email=fixture@example.invalid", "-c", "user.name=fixture", "commit", "-qm", "fixture"}} {
		command := exec.Command(git, args...)
		command.Dir = repo
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatal("prepare git fixture", err, string(out))
		}
	}
	driver := `import os,sys,subprocess,py_compile,sqlite3,http.server,threading,urllib.request,urllib.error,runpy
root=sys.argv[1]
subprocess.run([sys.argv[2],"clone","--quiet",os.path.join(root,"origin"),os.path.join(root,"release")],check=True)
print("PHASE pull success",flush=True)
py_compile.compile(os.path.join(root,"release","app.py"),doraise=True)
print("PHASE build success",flush=True)
db=sqlite3.connect(os.path.join(root,"deployment.db"))
db.execute("CREATE TABLE IF NOT EXISTS migrations(version INTEGER)")
db.execute("INSERT INTO migrations VALUES (1)");db.commit()
assert db.execute("SELECT version FROM migrations").fetchall()==[(1,)]
db.close();print("PHASE migration success",flush=True)
class Health(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(self.server.health);self.end_headers();self.wfile.write(b'health')
    def log_message(self,*args): pass
def restart():
    config=runpy.run_path(os.path.join(root,'release','app.py'))
    server=http.server.HTTPServer(('127.0.0.1',0),Health);server.health=config['HEALTH']
    thread=threading.Thread(target=server.serve_forever);thread.start()
    try:
        try: result=urllib.request.urlopen('http://127.0.0.1:%d/health'%server.server_port,timeout=3).status
        except urllib.error.HTTPError as e: result=e.code
        return result
    finally: server.shutdown();thread.join();server.server_close()
assert restart()==200
print("PHASE restart success\nPHASE health status:200",flush=True)
print("DB_PASSWORD="+os.environ['DB_PASSWORD'],flush=True)
with open(os.path.join(root,'release','app.py'),'w') as f: f.write('VERSION = 2\nHEALTH = 503\n')
py_compile.compile(os.path.join(root,'release','app.py'),doraise=True)
assert runpy.run_path(os.path.join(root,'release','app.py'))['VERSION']==2
assert restart()==503
print("ERROR release=2 code:503 rollback_required",flush=True)
subprocess.run([sys.argv[2],"-C",os.path.join(root,"release"),"checkout","--","app.py"],check=True)
assert restart()==200
assert runpy.run_path(os.path.join(root,'release','app.py'))['VERSION']==1
with open(os.path.join(root,'release','app.py')) as f: assert f.read()=='VERSION = 1\nHEALTH = 200\n'
print("PHASE rollback success status:200",flush=True)
`
	if err := os.WriteFile(filepath.Join(root, "deploy.py"), []byte(driver), 0600); err != nil {
		t.Fatal(err)
	}
	secret := "FixtureDeploymentSecret154"
	if err := os.WriteFile(filepath.Join(root, "deploy.env"), []byte("DB_PASSWORD="+secret+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := store.DefaultPrivacy()
	cfg.Mode = "rules"
	if _, err := h.core.SaveAppPrivacy(cfg); err != nil {
		t.Fatal(err)
	}
	r := rpcPrivacy(h.core, "file.read", protocol.FileParams{ConnectionID: h.connID, Path: filepath.Join(root, "deploy.env")})
	if !r.OK {
		t.Fatal(r.Error)
	}
	aliases := lifecycleAlias.FindAllString(r.Data.(protocol.FilePage).Text, -1)
	if len(aliases) != 1 {
		t.Fatal("missing deployment credential alias")
	}
	r = rpcPrivacy(h.core, "jobs.start", protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "acceptance-deploy", Script: `"$PYTHON" "$ROOT/deploy.py" "$ROOT" "$GIT"`, Cwd: root, Env: map[string]string{"PYTHON": python, "ROOT": root, "GIT": git, "DB_PASSWORD": aliases[0]}})
	if !r.OK {
		t.Fatal(r.Error)
	}
	job := r.Data.(protocol.Job)
	done := approveFile(t, h.core, job)
	if done.State != "succeeded" {
		t.Fatal("workflow failed", done)
	}
	r = rpcPrivacy(h.core, "jobs.output", protocol.ListParams{ID: job.ID})
	if !r.OK {
		t.Fatal(r.Error)
	}
	safe := outputText(r.Data.(protocol.OutputPage))
	for _, expected := range []string{"PHASE pull success", "PHASE build success", "PHASE migration success", "PHASE restart success", "PHASE health status:200", "ERROR release=2 code:503 rollback_required", "PHASE rollback success status:200"} {
		if !strings.Contains(safe, expected) {
			t.Errorf("lost workflow diagnostic %q", expected)
		}
	}
	if strings.Contains(safe, secret) {
		t.Fatal("deployment leaked echoed credential")
	}
	restored, _, err := h.core.privacyState.privacyMapper.Restore(safe, h.host.ID, 1<<20)
	if err != nil || !strings.Contains(restored, secret) {
		t.Fatal("deployment lost credential restore", err)
	}
	// An idempotent retry cannot clone/re-migrate/restart a second time.
	r = rpcPrivacy(h.core, "jobs.start", protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "acceptance-deploy", Script: `"$PYTHON" "$ROOT/deploy.py" "$ROOT" "$GIT"`, Cwd: root, Env: map[string]string{"PYTHON": python, "ROOT": root, "GIT": git, "DB_PASSWORD": aliases[0]}})
	if !r.OK || !r.Data.(protocol.Job).Reused || r.Data.(protocol.Job).ID != job.ID {
		t.Fatal("deployment retry repeated work", r.Error)
	}
}

func TestPrivacyAcceptanceDisconnectReconnectNoReplay(t *testing.T) {
	var executions atomic.Int32
	h := startSFTPLoopbackWithExec(t, "confirm", 2, func(command string, ch ssh.Channel) uint32 {
		if strings.Contains(command, "systemd-run") {
			return 127
		}
		payload, err := io.ReadAll(ch)
		if err != nil {
			return 127
		}
		cmd := exec.Command("/bin/sh", "-c", command)
		cmd.Stdin = bytes.NewReader(payload)
		cmd.Stdout, cmd.Stderr = ch, ch.Stderr()
		if strings.Contains(string(payload), "disconnect-once-marker") {
			executions.Add(1)
			if err := cmd.Run(); err != nil {
				return 127
			}
			_ = ch.Close() // Command completed, but SSH exit evidence is deliberately lost.
			return 0
		}
		if err := cmd.Run(); err != nil {
			return 1
		}
		return 0
	})
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.DefaultPrivacy()
	cfg.Mode = "rules"
	if _, err := h.core.SaveAppPrivacy(cfg); err != nil {
		t.Fatal(err)
	}
	params := protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "acceptance-disconnect", Script: `# disconnect-once-marker
printf x >> "$ROOT/once"
printf 'PASSWORD=FixtureDisconnectedSecret157'`, Env: map[string]string{"ROOT": dir}}
	r := rpcPrivacy(h.core, "jobs.start", params)
	if !r.OK {
		t.Fatal(r.Error)
	}
	done := approveFile(t, h.core, r.Data.(protocol.Job))
	if done.State != "unknown" || executions.Load() != 1 {
		t.Fatal("lost SSH evidence reported success or reran command", done.State, executions.Load())
	}
	r = rpcPrivacy(h.core, "jobs.output", protocol.ListParams{ID: done.ID})
	if !r.OK {
		t.Fatal(r.Error)
	}
	if strings.Contains(outputText(r.Data.(protocol.OutputPage)), "FixtureDisconnected") {
		t.Fatal("unterminated credential leaked on disconnect")
	}
	r = rpcPrivacy(h.core, "jobs.start", params)
	if !r.OK || r.Data.(protocol.Job).ID != done.ID || !r.Data.(protocol.Job).Reused {
		t.Fatal("retry did not preserve original uncertain execution", r.Error)
	}
	next, err := h.core.Reconnect(h.host.ID)
	if err != nil {
		t.Fatal(err)
	}
	next = awaitConnection(t, h.core, next.ID, "ready")
	r = rpcPrivacy(h.core, "jobs.start", protocol.StartParams{ConnectionID: next.ID, IdempotencyKey: "acceptance-after-reconnect", Script: "printf 'reconnected status:200\\n'"})
	if !r.OK {
		t.Fatal(r.Error)
	}
	health := approveFile(t, h.core, r.Data.(protocol.Job))
	if health.State != "succeeded" {
		t.Fatal("new command failed after reconnect", health)
	}
	got, err := os.ReadFile(filepath.Join(dir, "once"))
	if err != nil || string(got) != "x" || executions.Load() != 1 {
		t.Fatal("reconnect replayed completed side effect", err)
	}
}

func TestPrivacyAcceptanceCancellationAndTimeout(t *testing.T) {
	for _, reason := range []string{"cancel", "timeout"} {
		t.Run(reason, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			h := startSFTPLoopbackWithExec(t, "auto", 2, func(command string, ch ssh.Channel) uint32 {
				if strings.Contains(command, "systemd-run") {
					return 127
				}
				if _, err := io.Copy(io.Discard, ch); err != nil {
					return 127
				}
				_, _ = io.WriteString(ch, "PASSWORD=FixtureInterruptedSecret158")
				once.Do(func() { close(started) })
				<-release
				return 0
			})
			defer close(release)
			cfg := store.DefaultPrivacy()
			cfg.Mode = "rules"
			if _, err := h.core.SaveAppPrivacy(cfg); err != nil {
				t.Fatal(err)
			}
			p := protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "acceptance-" + reason, Script: "sleep 60"}
			if reason == "timeout" {
				p.RunTimeoutMS = 200
			}
			job, err := h.core.Start(p, "privacy-test")
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("SSH execution did not start")
			}
			if reason == "cancel" {
				if _, err := h.core.Cancel(job.ID, false); err != nil {
					t.Fatal(err)
				}
			}
			done := waitJob(t, h.core, job.ID)
			if done.State != "unknown" || done.ExecEvidence == nil || done.ExecEvidence.ProcessTreeCleared != nil {
				t.Fatal("uncertain remote execution or process cleanup reported as confirmed", done)
			}
			r := rpcPrivacy(h.core, "jobs.output", protocol.ListParams{ID: job.ID})
			if !r.OK {
				t.Fatal(r.Error)
			}
			if strings.Contains(outputText(r.Data.(protocol.OutputPage)), "FixtureInterrupted") {
				t.Fatal("partial credential leaked after interruption")
			}
		})
	}
}
