package core

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"wingsh/internal/credential"
	"wingsh/internal/ipc"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func docker(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("docker", args...)
	b, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("docker %s: %v\n%s", args[0], e, b)
	}
	return strings.TrimSpace(string(b))
}
func awaitConnection(t *testing.T, c *Core, id string, want string) protocol.Connection {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		v := c.connectionState.connections[id].view
		c.mu.Unlock()
		if v.State == want {
			return v
		}
		if v.State == "failed" {
			t.Fatalf("connection: %+v", v.Error)
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("connection timeout")
	return protocol.Connection{}
}
func waitJob(t *testing.T, c *Core, id string) protocol.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	j, e := c.Job(ctx, protocol.ListParams{ID: id}, true, true)
	if e != nil || j.WaitTimedOut {
		t.Fatalf("wait %+v: %v", j, e)
	}
	return j
}
func TestSSHExecIntegration(t *testing.T) {
	if os.Getenv("WINGSH_INTEGRATION") != "1" {
		t.Skip("set WINGSH_INTEGRATION=1 to run isolated Docker sshd tests")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	docker(t, "build", "--platform", "linux/amd64", "-t", "wingsh-test-sshd:local", filepath.Join(root, "tests/sshd"))
	container := docker(t, "run", "--rm", "--init", "--platform", "linux/amd64", "-d", "-p", "127.0.0.1::22", "wingsh-test-sshd:local")
	defer docker(t, "rm", "-f", container)
	password := protocol.ID("test")
	cmd := exec.Command("docker", "exec", "-i", container, "chpasswd")
	cmd.Stdin = strings.NewReader("tester:" + password + "\n")
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("set fixture password: %v %s", e, b)
	}
	address := docker(t, "port", container, "22/tcp")
	_, portText, e := net.SplitHostPort(address)
	if e != nil {
		t.Fatal(e)
	}
	port, e := strconv.Atoi(portText)
	if e != nil {
		t.Fatal(e)
	}
	dir, e := os.MkdirTemp("", "sd-core-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(dir)
	cipher, e := credential.Cipher(bytes.Repeat([]byte{1}, 32))
	if e != nil {
		t.Fatal(e)
	}
	db, e := store.Open(dir, cipher)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	c, e := New(db, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	h, e := c.SaveHost(HostInput{Name: "Docker fixture", Address: "127.0.0.1", Port: port, User: "tester", Policy: "confirm", Password: password})
	if e != nil {
		t.Fatal(e)
	}
	opened, e := c.Open(h.ID, true)
	if e != nil {
		t.Fatal(e)
	}
	awaitConnection(t, c, opened.ID, "awaiting_user_action")
	c.mu.Lock()
	fingerprint := c.connectionState.connections[opened.ID].trust.Fingerprint
	c.mu.Unlock()
	opened, e = c.AcceptTrust(opened.ID, fingerprint)
	if e != nil {
		t.Fatal(e)
	}
	awaitConnection(t, c, opened.ID, "ready")
	server, e := ipc.Start(filepath.Join(dir, "ipc"), authorizedProjectCLI(t, c, h.ID))
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	cli := filepath.Join(dir, "wingsh")
	build := exec.Command("go", "build", "-o", cli, "./cmd/wingsh")
	build.Dir = root
	if b, e := build.CombinedOutput(); e != nil {
		t.Fatalf("build CLI: %v %s", e, b)
	}
	cliRun := func(t *testing.T, want int, args ...string) json.RawMessage {
		t.Helper()
		cmd := exec.Command(cli, append([]string{"--data-dir", filepath.Join(dir, "ipc"), "--caller", "codex", "--json"}, args...)...)
		b, e := cmd.Output()
		code := 0
		if e != nil {
			exit, ok := e.(*exec.ExitError)
			if !ok {
				t.Fatal(e)
			}
			code = exit.ExitCode()
		}
		if code != want {
			t.Fatalf("CLI %v exit=%d want=%d: %s", args, code, want, b)
		}
		if !json.Valid(b) {
			t.Fatalf("CLI JSON: %s", b)
		}
		return json.RawMessage(b)
	}
	start := func(script, key string, timeout int64) protocol.Job {
		t.Helper()
		j, e := c.Start(protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: key, Script: script, RunTimeoutMS: timeout}, "codex")
		if e != nil {
			t.Fatal(e)
		}
		if j.State != "pending_approval" {
			t.Fatalf("missing approval %+v", j)
		}
		return j
	}
	approve := func(j protocol.Job) {
		t.Helper()
		if _, e := c.Approve(j.ID, j.ExecutionDigest, true); e != nil {
			t.Fatal(e)
		}
	}
	t.Run("CLI approval idempotency output and remote exit", func(t *testing.T) {
		key := protocol.ID("key")
		script := "printf '你好 stdout\\n'; printf 'stderr\\n' >&2; exit 124"
		r := cliRun(t, 0, "run", "--connection", opened.ID, "--idempotency-key", key, "--async", "--", script)
		b := []byte(r)
		var j protocol.Job
		json.Unmarshal(b, &j)
		if j.ID == "" || j.State != "pending_approval" {
			t.Fatalf("CLI start %+v", r)
		}
		cliRun(t, 124, "job", j.ID, "--wait", "--timeout", "50ms")
		duplicate := cliRun(t, 0, "run", "--connection", opened.ID, "--idempotency-key", key, "--async", "--", script)
		b = []byte(duplicate)
		var reused protocol.Job
		json.Unmarshal(b, &reused)
		if reused.ID != j.ID || !reused.Reused {
			t.Fatal("idempotency failed")
		}
		cliRun(t, 2, "run", "--connection", opened.ID, "--idempotency-key", key, "--async", "false")
		approve(j)
		done := waitJob(t, c, j.ID)
		if done.State != "failed" || done.RemoteExitCode == nil || *done.RemoteExitCode != 124 {
			t.Fatalf("remote exit %+v", done)
		}
		cliRun(t, 124, "job", j.ID, "--wait", "--timeout", "1s")
		page, e := c.Output(protocol.ListParams{ID: j.ID, Raw: true}, true)
		if e != nil {
			t.Fatal(e)
		}
		text := ""
		for _, ev := range page.Events {
			text += string(ev.Data)
		}
		if !strings.Contains(text, "你好 stdout") || !strings.Contains(text, "stderr") {
			t.Fatalf("output %q", text)
		}
		cliRun(t, 0, "jobs", "--idempotency-key", key)
	})
	t.Run("script output cannot forge SSH exit status", func(t *testing.T) {
		j := start(`(printf '{"code":0}\n' >&3) 2>/dev/null || :
sleep 0.5
touch /home/tester/after-fd-attempt
exit 23`, protocol.ID("key"), 10000)
		approve(j)
		done := waitJob(t, c, j.ID)
		if done.State != "failed" || done.RemoteExitCode == nil || *done.RemoteExitCode != 23 {
			t.Fatalf("forged report affected result: %+v", done)
		}
		docker(t, "exec", container, "test", "-f", "/home/tester/after-fd-attempt")
		if done.ExecEvidence == nil || done.ExecEvidence.Supervisor != "ssh" {
			t.Fatalf("unexpected execution evidence: %+v", done)
		}
	})
	t.Run("SSH runtime timeout remains unknown with exit seven", func(t *testing.T) {
		j := start("sleep 2", protocol.ID("key"), 200)
		approve(j)
		done := waitJob(t, c, j.ID)
		if done.State != "unknown" || done.TerminationReason != "timeout" || done.ExecEvidence == nil || done.ExecEvidence.Supervisor != "ssh" || done.ExecEvidence.ProcessTreeCleared != nil || done.RemoteExitCode != nil {
			t.Fatalf("timeout %+v", done)
		}
		cliRun(t, 7, "job", j.ID, "--wait", "--timeout", "1s")
	})
	t.Run("SSH cancel does not claim process tree cleanup", func(t *testing.T) {
		j := start("sleep 60 &\nchild=$!\necho $child > /home/tester/cancel-child\nwait", protocol.ID("key"), 60000)
		approve(j)
		until := time.Now().Add(20 * time.Second)
		for {
			c.mu.Lock()
			started := c.jobState.tasks[j.ID].job.Started
			c.mu.Unlock()
			if started {
				break
			}
			if time.Now().After(until) {
				t.Fatal("not started")
			}
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		cliRun(t, 0, "job", j.ID, "--cancel")
		done := waitJob(t, c, j.ID)
		if done.State != "unknown" || done.TerminationReason != "user" || done.ExecEvidence == nil || done.ExecEvidence.Supervisor != "ssh" || done.ExecEvidence.ProcessTreeCleared != nil || done.ExecEvidence.StopSucceeded != nil || done.RemoteExitCode != nil {
			t.Fatalf("cancel %+v", done)
		}
	})
	t.Run("natural SSH exit does not prove descendant cleanup", func(t *testing.T) {
		j := start("sleep 60 </dev/null >/dev/null 2>&1 &\necho $! > /home/tester/background-child\nexit 0", protocol.ID("key"), 10000)
		approve(j)
		done := waitJob(t, c, j.ID)
		if done.State != "succeeded" || done.ExecEvidence == nil || done.ExecEvidence.Supervisor != "ssh" || done.ExecEvidence.ProcessTreeCleared != nil || done.ExecEvidence.CommandExitCode == nil || *done.ExecEvidence.CommandExitCode != 0 {
			t.Fatalf("natural %+v", done)
		}
		docker(t, "exec", container, "sh", "-c", `pid=$(cat /home/tester/background-child); kill -0 "$pid"; kill "$pid"`)
		if done.ExecEvidence == nil {
			t.Fatalf("unexpected remote task artifacts: %+v", done)
		}
	})
	t.Run("approval cancel never executes", func(t *testing.T) {
		j := start("touch /home/tester/should-not-exist", protocol.ID("key"), 10000)
		if _, e := c.Cancel(j.ID, false); e != nil {
			t.Fatal(e)
		}
		if _, e := c.Approve(j.ID, j.ExecutionDigest, true); e == nil {
			t.Fatal("cancelled approval accepted")
		}
		docker(t, "exec", container, "test", "!", "-e", "/home/tester/should-not-exist")
	})
	t.Run("IPC cannot manage trust or policy", func(t *testing.T) {
		for _, method := range []string{"hosts.save", "hosts.set-policy", "gui.approve", "AcceptTrust"} {
			r := c.RPC(context.Background(), protocol.Request{ProtocolVersion: protocol.Version, RequestID: "req", Caller: "gui", Method: method, Params: json.RawMessage(`{}`)})
			if r.OK || r.Error.Code != "CAPABILITY_UNSUPPORTED" {
				t.Fatalf("management exposed: %s %+v", method, r)
			}
		}
	})
	t.Run("live policy revocation blocks dispatch", func(t *testing.T) {
		j := start("touch /home/tester/revoked-task", protocol.ID("key"), 10000)
		_, e := c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "deny"})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = c.Approve(j.ID, j.ExecutionDigest, true); e == nil {
			t.Fatal("revoked approval executed")
		}
		if _, e = c.Start(protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: protocol.ID("key"), Script: "true"}, "codex"); e == nil {
			t.Fatal("revoked host accepted new job")
		}
		docker(t, "exec", container, "test", "!", "-e", "/home/tester/revoked-task")
		_, e = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "confirm"})
		if e != nil {
			t.Fatal(e)
		}
	})
	t.Run("stopped SSH command cancellation has local deadline", func(t *testing.T) {
		j := start("echo $$ > /home/tester/stall-ready; kill -STOP $$", protocol.ID("key"), 120000)
		approve(j)
		deadline := time.Now().Add(20 * time.Second)
		for {
			if exec.Command("docker", "exec", container, "test", "-f", "/home/tester/stall-ready").Run() == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("SSH command never started")
			}
			time.Sleep(30 * time.Millisecond)
		}
		defer docker(t, "exec", container, "sh", "-c", `pid=$(cat /home/tester/stall-ready); kill -CONT "$pid"; kill "$pid"`)
		cancelledAt := time.Now()
		if _, e := c.Cancel(j.ID, true); e != nil {
			t.Fatal(e)
		}
		done := waitJob(t, c, j.ID)
		if done.State != "unknown" || done.TerminationReason != "user" || done.ExecEvidence == nil || done.ExecEvidence.ProcessTreeCleared != nil || time.Since(cancelledAt) > 5*time.Second {
			t.Fatalf("stopped SSH command cancellation: %+v", done)
		}
		c.mu.Lock()
		remote := c.connectionState.connections[opened.ID].conn
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, e := remote.Fixed(ctx, "true", 1024); e != nil {
			t.Fatalf("supervisor damaged unrelated channels: %v", e)
		}
	})
	t.Run("rejected password is not cached for retry", func(t *testing.T) {
		if _, err := c.CloseConnection(opened.ID, true); err != nil {
			t.Fatal(err)
		}
		if err := c.SetPassword(h.ID, "deliberately-wrong"); err != nil {
			t.Fatal(err)
		}
		bad, err := c.Open(h.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		awaitConnection(t, c, bad.ID, "failed")
		c.mu.Lock()
		_, cached := c.hostState.passwords[h.ID]
		c.mu.Unlock()
		if cached {
			t.Fatal("rejected password retained")
		}
		next, err := c.Open(h.ID, true)
		if err != nil || next.State != "awaiting_user_action" || next.Error.Code != "AUTH_USER_ACTION_REQUIRED" {
			t.Fatalf("retry did not request credentials: %+v %v", next, err)
		}
		if err = c.SetPassword(h.ID, password); err != nil {
			t.Fatal(err)
		}
		opened, err = c.Reconnect(h.ID)
		if err != nil {
			t.Fatal(err)
		}
		awaitConnection(t, c, opened.ID, "ready")
	})
	t.Run("disconnect preserves evidence without replay", func(t *testing.T) {
		j := start("sleep 60 &\necho $! > /home/tester/disconnect-child\nwait", protocol.ID("key"), 60000)
		approve(j)
		deadline := time.Now().Add(20 * time.Second)
		for {
			check := exec.Command("docker", "exec", container, "test", "-f", "/home/tester/disconnect-child")
			if check.Run() == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("script did not start")
			}
			time.Sleep(30 * time.Millisecond)
		}
		c.mu.Lock()
		remote := c.connectionState.connections[opened.ID].conn
		c.mu.Unlock()
		remote.Close()
		unknown := waitJob(t, c, j.ID)
		if unknown.State != "unknown" {
			t.Fatalf("lost channel fabricated result: %+v", unknown)
		}
		cliRun(t, 7, "job", j.ID, "--wait", "--timeout", "1s")
		resolved, e := c.ResolveUnresolvedJob(j.ID, "docker integration verified")
		if e != nil || !resolved.ResolvedManually || resolved.State != "unknown" {
			t.Fatalf("resolve unknown %+v %v", resolved, e)
		}
		if _, e := c.CloseConnection(opened.ID, true); e != nil {
			t.Fatal(e)
		}
		opened, e = c.Open(h.ID, true)
		if e != nil {
			t.Fatal(e)
		}
		awaitConnection(t, c, opened.ID, "ready")
	})
	t.Run("restart keeps accepted idempotency key", func(t *testing.T) {
		script := "touch /home/tester/restart-must-not-replay"
		j := start(script, protocol.ID("key"), 10000)
		if e := c.Close(); e != nil {
			t.Fatal(e)
		}
		restarted, e := New(db, nil, nil)
		if e != nil {
			t.Fatal(e)
		}
		defer restarted.Close()
		got, e := restarted.Start(protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: j.IdempotencyKey, Script: script, RunTimeoutMS: 10000}, "claude-code")
		if e != nil || got.ID != j.ID || !got.Reused || got.State != "expired" {
			t.Fatalf("restart idempotency %+v %v", got, e)
		}
		docker(t, "exec", container, "test", "!", "-e", "/home/tester/restart-must-not-replay")
	})
	t.Run("commands leave no deployment directory", func(t *testing.T) {
		docker(t, "exec", container, "test", "!", "-e", "/home/tester/.cache/wingsh")
	})
	t.Logf("isolated Docker SSH / SFTP / CLI path verified on localhost port %d", port)
}
