package core

import (
	"bytes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func TestLocalSecretRequest(t *testing.T) {
	c, workspace := secretBundleDevice(t)
	token := strings.Repeat("d", 64)
	grantAccess(t, c, token, workspace, t.TempDir())
	p := protocol.SecretParams{Environment: "test", IdempotencyKey: "local"}
	p.Items = []protocol.SecretItem{{Key: "OPS_PASSWORD", Type: "password", Purpose: "operations"}, {Key: "KEY_PEM", Type: "private_key", Purpose: "signing"}}
	r := accessRPC(c, token, "secrets.request", p)
	if !r.OK {
		t.Fatal(r.Error)
	}
	id := r.Data.(protocol.SecretStatus).RequestID
	if id == "" || c.secretOverview().Requests[0].Host != "" {
		t.Fatal("not local")
	}
	if err := c.DecideProjectSecrets(SecretDecision{ID: id, Action: "allow"}, nil); err == nil {
		t.Fatal("local request granted remote access")
	}
	password := protocol.ID("canary")
	if err := c.DecideProjectSecrets(SecretDecision{ID: id, Action: "save", Values: map[string]string{"OPS_PASSWORD": password}}, map[string][]byte{"KEY_PEM": []byte("synthetic file")}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"", id} {
		r = accessRPC(c, token, "secrets.list", protocol.SecretParams{Environment: p.Environment, RequestID: q})
		if !r.OK {
			t.Fatal(r.Error)
		}
		res := r.Data.(protocol.SecretStatus)
		raw, _ := json.Marshal(res)
		if len(res.Items) != 2 || res.Items[0].Status != "configured" || q != "" && res.State != "configured" || bytes.Contains(raw, []byte(password)) {
			t.Fatal("incorrect local state")
		}
	}
	p.IdempotencyKey = "already-configured"
	r = accessRPC(c, token, "secrets.request", p)
	if !r.OK || r.Data.(protocol.SecretStatus).State != "configured" || len(c.secretOverview().Requests) != 0 {
		t.Fatal("duplicate local prompt", r.Error)
	}
	for _, e := range c.secrets.catalog.Entries {
		if len(e.Grants)+len(e.Hosts)+len(e.Paths) != 0 {
			t.Fatal("local save bound to server")
		}
	}
	p.Items[0].Target = protocol.SecretTarget{Kind: "file", Path: "/tmp/example"}
	if accessRPC(c, token, "secrets.request", p).OK {
		t.Fatal("accepted mixed scope")
	}
}

func TestSudoSecretApproval(t *testing.T) {
	password := protocol.ID("canary")
	handler := func(command string, ch ssh.Channel) uint32 {
		if !strings.HasPrefix(command, "/usr/bin/sudo -k -S -p wingsh_") || !strings.HasSuffix(command, " -u root -- /usr/bin/systemctl restart demo") || strings.Contains(command, password) {
			return 11
		}
		marker := strings.Fields(command)[4]
		io.WriteString(ch.Stderr(), marker[:8])
		io.WriteString(ch.Stderr(), marker[8:])
		data, err := io.ReadAll(ch)
		if err != nil || string(data) != password+"\n" {
			return 12
		}
		io.WriteString(ch, password[:8])
		io.WriteString(ch, password[8:]+"\n")
		return 0
	}
	h := startSFTPLoopbackWithExec(t, "confirm", 3, handler)
	c := h.core
	key := make([]byte, 32)
	rand.Read(key)
	c.secrets.key = func(string, bool) (cipher.AEAD, error) { return credential.Cipher(key) }
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "demo", HostIDs: []string{h.host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("e", 64)
	grantAccess(t, c, token, w.ID, t.TempDir())
	if _, err = c.SetApprovalGrant(h.host.ID, 15); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"job_save", "job_once"} {
		name := "OPS"
		if action == "job_save" {
			name = "SAVE_ONLY"
		}
		r := accessRPC(c, token, "jobs.start", protocol.StartParams{ConnectionID: h.connID, Mode: "sudo", Script: "/usr/bin/systemctl restart demo", SudoSecret: name, SudoEnvironment: "test", ProvisionPurpose: "demo", IdempotencyKey: protocol.ID("test"), RunTimeoutMS: 3000})
		if !r.OK {
			t.Fatal(r.Error)
		}
		j := r.Data.(protocol.Job)
		d, err := c.Details(j.ID)
		if err != nil || d.SecretReview == nil || len(d.SecretReview.Missing) != 1 || !d.SecretReview.NewScope || j.State != "pending_approval" {
			t.Fatal("missing review", err)
		}
		if _, err = c.Approve(j.ID, j.ExecutionDigest, true); err == nil {
			t.Fatal("missing value accepted")
		}
		err = c.DecideProjectSecrets(SecretDecision{ID: j.ID, Action: action, Digest: j.ExecutionDigest, Values: map[string]string{name: password}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		done := waitJob(t, c, j.ID)
		if action == "job_save" && (done.Started || done.State != "cancelled" || done.TerminationReason != "secrets_saved_only" || c.secrets.filter(h.host.ID) != nil) {
			t.Fatal("expected save without execution", done.State, done.TerminationReason)
		}
		if action == "job_save" {
			status := accessRPC(c, token, "jobs.status", protocol.ListParams{ID: j.ID, WorkspaceID: w.ID})
			if !status.OK || status.Data.(protocol.Job).TerminationReason != "secrets_saved_only" {
				t.Fatal("save-only reason lost on AI read", status.Error)
			}
		}
		if action == "job_once" && done.State != "succeeded" {
			t.Fatal("combined approval failed", done.State, done.Error)
		}
	}
	start := func(script string) protocol.Response {
		return accessRPC(c, token, "jobs.start", protocol.StartParams{ConnectionID: h.connID, Mode: "sudo", Script: script, IdempotencyKey: protocol.ID("test"), SudoEnvironment: "test", SudoSecret: "OPS", RunTimeoutMS: 3000})
	}
	cmd := "/usr/bin/systemctl restart demo"
	if start(cmd+"; id").OK || start("/bin/sh").OK {
		t.Fatal("unrestricted sudo")
	}
	submit := func(pending bool) protocol.Job {
		t.Helper()
		r := start(cmd)
		if !r.OK {
			t.Fatal(r.Error)
		}
		job := r.Data.(protocol.Job)
		if (job.State == "pending_approval") != pending {
			t.Fatal("unexpected approval state", job.State)
		}
		return job
	}
	verify := func(j protocol.Job) {
		t.Helper()
		done := waitJob(t, c, j.ID)
		if done.State != "succeeded" {
			t.Fatal("authentication failed", done.State, done.Error, done.RemoteExitCode)
		}
		page, err := c.Output(protocol.ListParams{ID: j.ID}, false)
		if err != nil {
			t.Fatal(err)
		}
		d, err := c.Details(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal([]any{page, d, done})
		if bytes.Contains(raw, []byte(password)) || !bytes.Contains(raw, []byte("[protected]")) {
			t.Fatal("secret echo protection")
		}
	}
	j := submit(true)
	if _, err = c.Approve(j.ID, j.ExecutionDigest, true); err != nil {
		t.Fatal(err)
	}
	verify(j)
	if len(c.secretOverview().Entries[1].Locations) != 0 {
		t.Fatal("one-shot grant persisted")
	}
	j = submit(true)
	if err = c.DecideProjectSecrets(SecretDecision{Action: "job_remember", ID: j.ID, Digest: j.ExecutionDigest}, nil); err != nil {
		t.Fatal(err)
	}
	verify(j)
	verify(submit(false))
	r := start("/usr/bin/systemctl restart other")
	if !r.OK || r.Data.(protocol.Job).State != "pending_approval" {
		t.Fatal("scope widened")
	}
	e := c.secretOverview().Entries[1]
	setPolicy := func(policy string) {
		if err := c.DecideProjectSecrets(SecretDecision{ID: e.ID, Version: e.Version, Action: "policy", Policy: policy}, nil); err != nil {
			t.Fatal(err)
		}
	}
	setPolicy("confirm")
	j = submit(true)
	setPolicy("deny")
	if done := approveFile(t, c, j); done.Started || done.State != "failed" {
		t.Fatal("stale permission executed")
	}
	if start(cmd).OK {
		t.Fatal("denied use accepted")
	}
}

func TestProjectSecretCombinedFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux SFTP metadata checks")
	}
	h, token, p := secretFixture(t, "auto")
	c := h.core
	path := p.Items[0].Target.Path
	apply := func() protocol.Job {
		t.Helper()
		r := accessRPC(c, token, "secrets.apply", protocol.SecretParams{Review: true, ProvisionPurpose: "database access", Environment: p.Environment, HostID: p.HostID, ConnectionID: h.connID, Path: path, Fields: map[string]string{"TOKEN": "TOKEN", "PASS": "PASS"}, IdempotencyKey: protocol.ID("write")})
		if !r.OK {
			t.Fatal(r.Error)
		}
		return r.Data.(protocol.Job)
	}
	j := apply()
	d, err := c.Details(j.ID)
	if err != nil || j.State != "pending_approval" || d.SecretReview == nil || len(d.SecretReview.Missing) != 2 {
		t.Fatal("missing scope review", err)
	}
	vals := map[string]string{"TOKEN": protocol.ID("token"), "PASS": protocol.ID("pass")}
	if err = c.DecideProjectSecrets(SecretDecision{ID: j.ID, Action: "job_remember", Digest: j.ExecutionDigest, Values: vals}, nil); err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, c, j.ID)
	if done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
		t.Fatal("unexpected result", done.State, done.Error)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "PASS="+vals["PASS"]+"\nTOKEN="+vals["TOKEN"]+"\n" {
		t.Fatal("combined write mismatch", err)
	}
	if !c.secrets.protected(p.HostID, path) {
		t.Fatal("missing path protection")
	}
	if done = waitJob(t, c, apply().ID); done.State != "succeeded" {
		t.Fatal("scope not remembered", done.Error)
	}
	entry := c.secretOverview().Entries[0]
	if err = c.DecideProjectSecrets(SecretDecision{ID: entry.ID, Action: "policy", Policy: "confirm", Version: entry.Version}, nil); err != nil {
		t.Fatal(err)
	}
	if j = apply(); j.State != "pending_approval" {
		t.Fatal("one key required confirmation")
	}
	if err = c.DecideProjectSecrets(SecretDecision{ID: entry.ID, Action: "revoke", Version: entry.Version}, nil); err != nil {
		t.Fatal(err)
	}
	if done = approveFile(t, c, j); done.Started || done.State != "failed" {
		t.Fatal("revocation bypassed")
	}
}

func TestSudoPromptRejectsAmbiguousInput(t *testing.T) {
	for _, tc := range []struct {
		chunks []string
		want   int
	}{
		{[]string{"notice", "fresh-marker"}, 0},
		{[]string{"fresh-", "wrong"}, 0},
		{[]string{"fresh-marker extra"}, 0},
		{[]string{"fresh-", "marker", "fresh-marker"}, 1},
	} {
		pr, pw := io.Pipe()
		calls := 0
		w := sudoPrompt{marker: []byte("fresh-marker"), stdin: pw, stderr: io.Discard, authenticate: func(io.Writer) error { calls++; return nil }}
		for _, chunk := range tc.chunks {
			if _, err := w.Write([]byte(chunk)); err != nil {
				t.Fatal(err)
			}
		}
		if calls != tc.want || !w.done {
			t.Fatalf("unexpected authentication count %d for %q", calls, tc.chunks)
		}
		if _, err := pr.Read(make([]byte, 1)); err != io.EOF {
			t.Fatal("authentication input left open")
		}
		pr.Close()
	}
}

func TestSecretLookupIsReadOnlyAndScoped(t *testing.T) {
	c, w := secretBundleDevice(t)
	token := strings.Repeat("d", 64)
	grantAccess(t, c, token, w, t.TempDir())
	p := protocol.SecretParams{Environment: "prod", IdempotencyKey: "original", Items: []protocol.SecretItem{{Key: "PAY_TOKEN", Type: "token", Purpose: "checkout"}}}
	// Discard the submission response as if IPC had lost it.
	if r := accessRPC(c, token, "secrets.request", p); !r.OK {
		t.Fatal(r.Error)
	}
	pending := c.secretOverview().Requests
	if len(pending) != 1 {
		t.Fatal("missing request")
	}
	lookup := func(token string, q protocol.SecretParams, state string) {
		t.Helper()
		r := accessRPC(c, token, "secrets.list", q)
		if state == "" {
			if r.OK || r.Error.Code != "NOT_FOUND" || r.Data != nil {
				t.Fatal("foreign receipt disclosed", r)
			}
			return
		}
		if !r.OK {
			t.Fatal(r.Error)
		}
		v := r.Data.(protocol.SecretStatus)
		if v.Scope != "local" || v.TargetGranted != nil || v.RequestID != pending[0].ID || v.State != state {
			t.Fatal(v)
		}
	}
	lookup(token, p, "pending")
	other, err := c.SaveWorkspace(WorkspaceInput{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	otherToken := strings.Repeat("a", 64)
	grantAccess(t, c, otherToken, other.ID, t.TempDir())
	lookup(otherToken, p, "")
	q := p
	q.Environment = "test"
	lookup(token, q, "")
	q = p
	q.IdempotencyKey = "missing"
	lookup(token, q, "")
	q = p
	q.Items = []protocol.SecretItem{{Key: "PAY_TOKEN", Type: "token", Purpose: "other"}}
	lookup(token, q, "")
	if len(c.secretOverview().Requests) != 1 {
		t.Fatal("lookup changed queue")
	}
	if err = c.DecideProjectSecrets(SecretDecision{ID: pending[0].ID, Action: "reject"}, nil); err != nil {
		t.Fatal(err)
	}
	lookup(token, p, "rejected")
	if len(c.secretOverview().Requests) != 0 {
		t.Fatal("lookup reopened request")
	}
}

func TestSecretOverviewIsNotTargetConsent(t *testing.T) {
	target := protocol.SecretTarget{Kind: "env", Path: "/opt/shop/.env", Field: "PAY_TOKEN"}
	e := secretEntry{Key: "KEY", Type: "token", Workspace: "w", Environment: "prod", Sealed: []byte{1}, Grants: []secretBinding{{Host: "h", Trust: "trust", Target: target, ID: "g"}}}
	s := secretCatalog{Entries: []secretEntry{e}}
	p := protocol.SecretParams{HostID: "h", WorkspaceID: "w", Environment: "prod"}
	v := s.status(p, "trust")
	if v.Scope != "host_summary" || v.TargetGranted != nil || v.Items[0].Status != "ready" {
		t.Fatal(v)
	}
	r := secretRequest{Host: "h", Trust: "trust", Workspace: "w", Environment: "prod", Decision: "allow", Grants: []string{"g"}, Items: []protocol.SecretItem{{Key: e.Key, Type: e.Type, Target: target}}}
	check := func(want bool) {
		t.Helper()
		got := s.requestStatus(r)
		if got.Scope != "exact_target" || got.TargetGranted == nil || *got.TargetGranted != want {
			t.Fatal(got)
		}
	}
	check(true)
	r.Trust = "changed"
	check(false)
	r.Trust = "trust"
	r.Items[0].Target.Field = "ANOTHER_FIELD"
	check(false)
	r.Items[0].Target = target
	r.Items = append(r.Items, protocol.SecretItem{Key: "MISSING", Type: "token", Target: target})
	check(false)
}

func TestSecretLookupMergedPendingKeys(t *testing.T) {
	c, w := secretBundleDevice(t)
	token := strings.Repeat("d", 64)
	grantAccess(t, c, token, w, t.TempDir())
	p := protocol.SecretParams{Environment: "prod", IdempotencyKey: "original", Items: []protocol.SecretItem{{Key: "PAY_TOKEN", Type: "token", Purpose: "checkout"}}}
	call := func(method string, params protocol.SecretParams, want string) string {
		t.Helper()
		r := accessRPC(c, token, method, params)
		if !r.OK {
			if r.Error != nil && r.Error.Code == want {
				return ""
			}
			t.Fatal(method, r.Error)
		}
		status := r.Data.(protocol.SecretStatus)
		if status.State != want || status.RequestID == "" {
			t.Fatalf("%s: got %s, expected %s", method, status.State, want)
		}
		return status.RequestID
	}
	id := call("secrets.request", p, "pending")
	other := p
	other.Environment, other.IdempotencyKey = "test", "other"
	call("secrets.request", other, "pending")
	// A matching pending request must not hide a later, conflicting key.
	conflict := p
	conflict.IdempotencyKey = other.IdempotencyKey
	call("secrets.request", conflict, "IDEMPOTENCY_CONFLICT")
	alias := p
	alias.IdempotencyKey = "second"
	call("secrets.list", alias, "NOT_FOUND")
	key := c.secrets.key
	c.secrets.key = func(string, bool) (cipher.AEAD, error) { return nil, os.ErrPermission }
	call("secrets.request", alias, "SECRETS_LOCKED")
	c.secrets.key = key
	call("secrets.list", alias, "NOT_FOUND")
	if call("secrets.list", p, "pending") != id {
		t.Fatal("failed merge changed the original receipt")
	}
	if call("secrets.request", alias, "pending") != id || call("secrets.request", alias, "pending") != id || len(c.secretOverview().Requests) != 2 {
		t.Fatal("duplicate approval or receipt changed")
	}
	c.secrets.mu.Lock()
	err := c.loadSecrets()
	c.secrets.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if call("secrets.list", alias, "pending") != id {
		t.Fatal("merged key not persisted")
	}
	wrong := alias
	wrong.Environment = "test"
	call("secrets.list", wrong, "NOT_FOUND")
	call("secrets.request", wrong, "IDEMPOTENCY_CONFLICT")
	wrong = alias
	wrong.Items = []protocol.SecretItem{{Key: "PAY_TOKEN", Type: "token", Purpose: "different"}}
	call("secrets.list", wrong, "NOT_FOUND")
	call("secrets.request", wrong, "IDEMPOTENCY_CONFLICT")
	if err := c.DecideProjectSecrets(SecretDecision{ID: id, Action: "reject"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, q := range []protocol.SecretParams{p, alias} {
		if call("secrets.list", q, "rejected") != id || call("secrets.request", q, "rejected") != id {
			t.Fatal("lost original decision")
		}
	}
	if len(c.secretOverview().Requests) != 1 {
		t.Fatal("reopened rejected request")
	}
}
