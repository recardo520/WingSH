package core

import (
	"bufio"
	"bytes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func TestSecretReviewFollowsJobAuthorization(t *testing.T) {
	for _, kind := range []string{"env", "file", "sudo", "http", "postgres"} {
		t.Run(kind, func(t *testing.T) {
			entry := secretEntry{ID: "secret", Workspace: "workspace", Environment: "production", Key: "OPS", Policy: "follow", Version: 1, Revision: 2, Sealed: []byte{1}}
			use := secretChange{Workspace: entry.Workspace, Environment: entry.Environment, Trust: "trust", Refs: []secretReference{{ID: entry.ID, Key: entry.Key, Version: entry.Version, Revision: entry.Revision}}}
			if kind == "env" || kind == "file" {
				use.Spec.Path = "/tmp/new-target"
				if kind == "env" {
					use.Refs[0].Field = "PASSWORD"
				}
			} else {
				use.Kind, use.Command = kind, "new-operation"
			}
			for _, known := range []bool{false, true} {
				for _, policy := range []string{"", "follow", "confirm", "deny", "invalid"} {
					t.Run(policy+"/remembered="+strconv.FormatBool(known), func(t *testing.T) {
						cat := secretCatalog{Entries: []secretEntry{entry}}
						cat.Entries[0].Policy = policy
						v := use
						v.Refs = append([]secretReference(nil), use.Refs...)
						if known {
							v.Refs[0].Grant = "grant"
							cat.Entries[0].Grants = []secretBinding{{ID: "grant", Host: "host", Trust: v.Trust, Target: v.target(v.Refs[0])}}
						}
						review, err := v.requiresReview(cat, "host", false)
						if policy == "deny" || policy == "invalid" {
							if err == nil {
								t.Fatal("invalid or denied policy accepted")
							}
						} else if err != nil || review != (policy == "confirm") {
							t.Fatalf("review=%t error=%v, policy=%q", review, err, policy)
						}
					})
				}
			}
			for _, field := range []string{"version", "revision", "identity", "grant"} {
				cat := secretCatalog{Entries: []secretEntry{entry}}
				v := use
				v.Refs = append([]secretReference(nil), use.Refs...)
				switch field {
				case "version":
					cat.Entries[0].Version++
				case "revision":
					cat.Entries[0].Revision++
				case "identity":
					cat.Entries[0].ID = "replacement"
				case "grant":
					v.Refs[0].Grant = "revoked"
				}
				if _, err := v.requiresReview(cat, "host", false); err == nil {
					t.Fatalf("stale %s accepted", field)
				}
			}
			missing := use
			missing.Refs = []secretReference{{Key: "MISSING", CreateType: "password"}}
			if review, err := missing.requiresReview(secretCatalog{}, "host", true); err != nil || !review {
				t.Fatalf("missing secret must require review, got review=%t error=%v", review, err)
			}
			if _, err := missing.requiresReview(secretCatalog{}, "host", false); err == nil {
				t.Fatal("missing secret accepted at execution")
			}
		})
	}
}

func TestMixedSecretPoliciesRequireStrictestDecision(t *testing.T) {
	use := secretChange{Workspace: "w", Environment: "prod", Refs: []secretReference{{ID: "one", Key: "ONE", Version: 1}, {ID: "two", Key: "TWO", Version: 1}}}
	cat := secretCatalog{Entries: []secretEntry{{ID: "one", Key: "ONE", Workspace: "w", Environment: "prod", Version: 1, Policy: "follow", Sealed: []byte{1}}, {ID: "two", Key: "TWO", Workspace: "w", Environment: "prod", Version: 1, Policy: "confirm", Sealed: []byte{2}}}}
	if review, err := use.requiresReview(cat, "host", false); err != nil || !review {
		t.Fatal("confirmation on one key was ignored", err)
	}
	cat.Entries[1].Policy = "deny"
	if _, err := use.requiresReview(cat, "host", false); err == nil {
		t.Fatal("denial on one key was ignored")
	}
}

func createLocalTestSecret(t *testing.T, c *Core, token, environment, kind string) (SecretSummary, string) {
	t.Helper()
	response := accessRPC(c, token, "secrets.request", protocol.SecretParams{Environment: environment, IdempotencyKey: protocol.ID("local-secret"), Items: []protocol.SecretItem{{Key: "AUTH", Type: kind, Purpose: "isolated authorization test"}}})
	if !response.OK {
		t.Fatal(response.Error)
	}
	value := protocol.ID("synthetic-value")
	if err := c.DecideProjectSecrets(SecretDecision{ID: response.Data.(protocol.SecretStatus).RequestID, Action: "save", Values: map[string]string{"AUTH": value}}, nil); err != nil {
		t.Fatal(err)
	}
	for _, entry := range c.secretOverview().Entries {
		if entry.Key == "AUTH" && entry.Environment == environment {
			return entry, value
		}
	}
	t.Fatal("local secret not saved")
	return SecretSummary{}, ""
}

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
		fields := strings.Fields(command)
		if len(fields) < 10 || !strings.HasPrefix(command, "/usr/bin/sudo -k -S -p '") || !strings.Contains(command, " -- /usr/bin/python3 -I -c ") || strings.Contains(command, password) {
			return 11
		}
		marker := strings.Trim(fields[4], "'")
		io.WriteString(ch.Stderr(), marker[:8])
		io.WriteString(ch.Stderr(), marker[8:])
		reader := bufio.NewReader(ch)
		line, err := reader.ReadString('\n')
		if err != nil || line != password+"\n" {
			return 12
		}
		ready := strings.Trim(fields[len(fields)-2], "'")
		io.WriteString(ch.Stderr(), ready)
		length, err := reader.ReadString('\n')
		if err != nil {
			return 13
		}
		size, err := strconv.Atoi(strings.TrimSpace(length))
		if err != nil || size > 1<<20 {
			return 14
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(reader, data); err != nil {
			return 15
		}
		var spec protocol.SudoExecution
		if json.Unmarshal(data, &spec) != nil || spec.Script != "/usr/bin/systemctl restart demo" || len(spec.Stdin) != 0 || bytes.Contains(data, []byte(password)) {
			return 16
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
	for _, structured := range []bool{false, true} {
		p := protocol.StartParams{ConnectionID: h.connID, Mode: "sudo", Script: "/usr/bin/systemctl restart demo", SudoSecret: "OPS", SudoEnvironment: "test", ProvisionPurpose: "demo", IdempotencyKey: protocol.ID("obsolete")}
		if structured {
			p.Sudo = &protocol.SudoExecution{User: "root", Argv: []string{"/usr/bin/systemctl", "restart", "demo"}}
		}
		response := accessRPC(c, token, "jobs.start", p)
		if response.OK || response.Error == nil || response.Error.Code != "INVALID_ARGUMENT" {
			t.Fatal("accepted unstructured or conflicting sudo input", response.Error)
		}
	}
	for _, action := range []string{"job_save", "job_once"} {
		name := "OPS"
		if action == "job_save" {
			name = "SAVE_ONLY"
		}
		r := accessRPC(c, token, "jobs.start", protocol.StartParams{ConnectionID: h.connID, Mode: "sudo", Sudo: &protocol.SudoExecution{User: "root", Script: "/usr/bin/systemctl restart demo", Interpreter: "/bin/sh"}, SudoSecret: name, SudoEnvironment: "test", ProvisionPurpose: "demo", IdempotencyKey: protocol.ID("test"), RunTimeoutMS: 3000})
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
	if err = c.RevokeApprovalGrant(h.host.ID); err != nil {
		t.Fatal(err)
	}
	start := func(script string) protocol.Response {
		return accessRPC(c, token, "jobs.start", protocol.StartParams{ConnectionID: h.connID, Mode: "sudo", Sudo: &protocol.SudoExecution{User: "root", Script: script, Interpreter: "/bin/sh"}, IdempotencyKey: protocol.ID("test"), SudoEnvironment: "test", SudoSecret: "OPS", RunTimeoutMS: 3000})
	}
	cmd := "/usr/bin/systemctl restart demo"
	for _, script := range []string{cmd + "; id", "/bin/sh"} {
		response := start(script)
		if !response.OK || response.Data.(protocol.Job).State != "pending_approval" {
			t.Fatal("new operation did not require exact review", response.Error)
		}
		job := response.Data.(protocol.Job)
		if _, err := c.Approve(job.ID, job.ExecutionDigest, false); err != nil {
			t.Fatal(err)
		}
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
	if _, err = c.SetApprovalGrant(h.host.ID, 15); err != nil {
		t.Fatal(err)
	}
	verify(submit(false))
	if err = c.RevokeApprovalGrant(h.host.ID); err != nil {
		t.Fatal(err)
	}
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

func TestSudoAutoHostFollowsSecretPolicyForNewCommands(t *testing.T) {
	password := protocol.ID("sudo-password")
	var executions int
	handler := func(command string, ch ssh.Channel) uint32 {
		fields := strings.Fields(command)
		if len(fields) < 10 || !strings.HasPrefix(command, "/usr/bin/sudo -k -S -p '") || strings.Contains(command, password) {
			return 11
		}
		prompt := strings.Trim(fields[4], "'")
		io.WriteString(ch.Stderr(), prompt)
		reader := bufio.NewReader(ch)
		if line, err := reader.ReadString('\n'); err != nil || line != password+"\n" {
			return 12
		}
		ready := strings.Trim(fields[len(fields)-2], "'")
		io.WriteString(ch.Stderr(), ready)
		length, err := reader.ReadString('\n')
		if err != nil {
			return 13
		}
		size, err := strconv.Atoi(strings.TrimSpace(length))
		if err != nil || size > 1<<20 {
			return 14
		}
		data := make([]byte, size)
		if _, err = io.ReadFull(reader, data); err != nil {
			return 15
		}
		var spec protocol.SudoExecution
		if json.Unmarshal(data, &spec) != nil || len(spec.Argv) == 0 || bytes.Contains(data, []byte(password)) {
			return 16
		}
		executions++
		io.WriteString(ch, "ok\n")
		return 0
	}
	h := startSFTPLoopbackWithExec(t, "auto", 3, handler)
	c := h.core
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	c.secrets.key = func(string, bool) (cipher.AEAD, error) { return credential.Cipher(key) }
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "sudo-auto", HostIDs: []string{h.host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("f", 64)
	grantAccess(t, c, token, w.ID, t.TempDir())
	if err = c.DecideProjectSecrets(SecretDecision{
		ID: w.ID, Environment: "production", Key: "OPS", Type: "password", Purpose: "approved sudo authentication",
		Action: "create", Values: map[string]string{"OPS": password},
	}, nil); err != nil {
		t.Fatal(err)
	}

	start := func(argv ...string) protocol.Job {
		t.Helper()
		response := accessRPC(c, token, "jobs.start", protocol.StartParams{
			ConnectionID: h.connID, Mode: "sudo", Sudo: &protocol.SudoExecution{User: "root", Argv: argv},
			SudoSecret: "OPS", SudoEnvironment: "production", IdempotencyKey: protocol.ID("sudo-auto"), RunTimeoutMS: 3000,
		})
		if !response.OK {
			t.Fatal(response.Error)
		}
		job := response.Data.(protocol.Job)
		if job.State == "pending_approval" {
			t.Fatal("automatic host with follow policy unexpectedly required command approval")
		}
		return job
	}
	for _, argv := range [][]string{{"/usr/bin/id", "-u"}, {"/usr/bin/uname", "-s"}} {
		job := start(argv...)
		if done := waitJob(t, c, job.ID); done.State != "succeeded" {
			t.Fatalf("automatic sudo failed for %v: %s %v", argv, done.State, done.Error)
		}
	}
	if executions != 2 {
		t.Fatalf("executed %d commands, want 2", executions)
	}

	entry := c.secretOverview().Entries[0]
	if err = c.DecideProjectSecrets(SecretDecision{ID: entry.ID, Version: entry.Version, Action: "policy", Policy: "confirm"}, nil); err != nil {
		t.Fatal(err)
	}
	response := accessRPC(c, token, "jobs.start", protocol.StartParams{
		ConnectionID: h.connID, Mode: "sudo", Sudo: &protocol.SudoExecution{User: "root", Argv: []string{"/usr/bin/uptime"}},
		SudoSecret: "OPS", SudoEnvironment: "production", IdempotencyKey: protocol.ID("sudo-secret-confirm"), RunTimeoutMS: 3000,
	})
	if !response.OK || response.Data.(protocol.Job).State != "pending_approval" {
		t.Fatal("explicit secret confirmation did not require approval", response.Error)
	}
	job := response.Data.(protocol.Job)
	if _, err = c.Approve(job.ID, job.ExecutionDigest, false); err != nil {
		t.Fatal(err)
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
		r := accessRPC(c, token, "secrets.apply", protocol.SecretParams{ProvisionPurpose: "database access", Environment: p.Environment, HostID: p.HostID, ConnectionID: h.connID, Path: path, Fields: map[string]string{"TOKEN": "TOKEN", "PASS": "PASS"}, IdempotencyKey: protocol.ID("write")})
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

func TestProjectSecretNewTargetsFollowHostAuthorization(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux SFTP metadata checks")
	}
	for _, authorization := range []string{"auto", "confirm", "temporary", "inspection-only"} {
		t.Run(authorization, func(t *testing.T) {
			policy := "confirm"
			if authorization == "auto" {
				policy = "auto"
			}
			h, token, p := secretFixture(t, policy)
			c := h.core
			_, value := createLocalTestSecret(t, c, token, p.Environment, "text")
			if authorization == "temporary" {
				if _, err := c.SetApprovalGrant(h.host.ID, 15); err != nil {
					t.Fatal(err)
				}
			} else if authorization == "inspection-only" {
				if _, err := c.SetInspectionGrant(h.host.ID, []string{"disk"}, 15); err != nil {
					t.Fatal(err)
				}
			}
			for _, suffix := range []string{".acceptance-one", ".acceptance-two", ".whole-file"} {
				target := p.Items[0].Target.Path + suffix
				params := protocol.SecretParams{Environment: p.Environment, HostID: p.HostID, ConnectionID: h.connID, Path: target, Fields: map[string]string{"PASSWORD": "AUTH"}, IdempotencyKey: protocol.ID("new-secret-target")}
				want := "PASSWORD=" + value + "\n"
				if suffix == ".whole-file" {
					params.Fields, params.From, want = nil, "AUTH", value
				}
				response := accessRPC(c, token, "secrets.apply", params)
				if !response.OK {
					t.Fatal(response.Error)
				}
				job := response.Data.(protocol.Job)
				pending := authorization == "confirm" || authorization == "inspection-only"
				if (job.State == "pending_approval") != pending {
					t.Fatalf("authorization=%s state=%s", authorization, job.State)
				}
				if pending {
					if _, err := os.Stat(target); !os.IsNotExist(err) {
						t.Fatal("unapproved write touched target", err)
					}
					if _, err := c.Approve(job.ID, job.ExecutionDigest, true); err != nil {
						t.Fatal(err)
					}
				}
				done := waitJob(t, c, job.ID)
				if done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
					t.Fatal("project-secret write failed", done.State, done.Error)
				}
				got, err := os.ReadFile(target)
				if err != nil || string(got) != want {
					t.Fatal("project-secret file contents mismatch", err)
				}
				if !c.secrets.protected(p.HostID, target) || len(c.secretOverview().Entries[0].Locations) != 0 {
					t.Fatal("protection missing or scope persisted without a request")
				}
			}
		})
	}
}

func TestProjectSecretQueuedUsesRespectRevocation(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux SFTP metadata checks")
	}
	for _, action := range []string{"revoke", "confirm", "deny", "replace", "delete", "temporary-revoke", "temporary-expire"} {
		t.Run(action, func(t *testing.T) {
			policy := "auto"
			if strings.HasPrefix(action, "temporary-") {
				policy = "confirm"
			}
			h, token, p := secretFixture(t, policy)
			c := h.core
			entry, value := createLocalTestSecret(t, c, token, p.Environment, "text")
			if policy == "confirm" {
				if _, err := c.SetApprovalGrant(h.host.ID, 15); err != nil {
					t.Fatal(err)
				}
			}
			c.mu.Lock()
			c.jobState.scheduler.scheduling = true
			c.mu.Unlock()
			params := protocol.SecretParams{Environment: p.Environment, HostID: p.HostID, ConnectionID: h.connID, Path: p.Items[0].Target.Path + ".queued", Fields: map[string]string{"PASSWORD": entry.Key}, IdempotencyKey: protocol.ID("queued-secret")}
			response := accessRPC(c, token, "secrets.apply", params)
			if !response.OK || response.Data.(protocol.Job).State != "queued" {
				t.Fatal("expected automatically authorized queued write", response)
			}
			job := response.Data.(protocol.Job)
			decision := SecretDecision{ID: entry.ID, Version: entry.Version, Action: action}
			switch action {
			case "confirm", "deny":
				decision.Action, decision.Policy = "policy", action
			case "replace":
				decision.Values = map[string]string{entry.Key: protocol.ID("replacement")}
			case "temporary-revoke":
				if err := c.RevokeApprovalGrant(h.host.ID); err != nil {
					t.Fatal(err)
				}
			case "temporary-expire":
				c.mu.Lock()
				grant := c.hostState.approvalGrants[h.host.ID]
				grant.ExpiresAt = time.Now().Add(-time.Second)
				c.hostState.approvalGrants[h.host.ID] = grant
				c.mu.Unlock()
				c.expireApprovalGrants()
			}
			if !strings.HasPrefix(action, "temporary-") {
				if err := c.DecideProjectSecrets(decision, nil); err != nil {
					t.Fatal(err)
				}
			}
			c.mu.Lock()
			c.jobState.scheduler.scheduling = false
			c.schedule()
			c.mu.Unlock()
			done := waitJob(t, c, job.ID)
			if done.Started || done.State != "failed" && done.State != "cancelled" {
				t.Fatal("invalidated write executed", done.State, done.Error)
			}
			if _, err := os.Stat(params.Path); !os.IsNotExist(err) {
				t.Fatal("invalidated write touched the target", err)
			}
			if action == "revoke" {
				// Revoking remembered scopes fences the frozen task. It does not
				// silently change follow to deny for a freshly authorized operation.
				params.IdempotencyKey = protocol.ID("fresh-secret")
				response = accessRPC(c, token, "secrets.apply", params)
				if !response.OK || response.Data.(protocol.Job).State == "pending_approval" {
					t.Fatal("fresh follow-host request required target approval", response)
				}
				if fresh := waitJob(t, c, response.Data.(protocol.Job).ID); fresh.State != "succeeded" {
					t.Fatal("fresh follow-host write failed", fresh.State, fresh.Error)
				}
				if got, err := os.ReadFile(params.Path); err != nil || string(got) != "PASSWORD="+value+"\n" {
					t.Fatal("fresh follow-host write had wrong content", err)
				}
			}
		})
	}
}

func TestSudoPromptRejectsAmbiguousInput(t *testing.T) {
	for _, tc := range []struct {
		chunks []string
		want   int
		closed bool
	}{
		{[]string{"notice", "fresh-marker", "another prompt"}, 1, true},
		{[]string{"fresh-", "wrong"}, 0, false},
		{[]string{"fresh-marker extra"}, 1, true},
		{[]string{"fresh-", "marker", "fresh-marker"}, 1, true},
	} {
		pr, pw := io.Pipe()
		calls := 0
		w := sudoTransport{prompt: []byte("fresh-marker"), ready: []byte("payload-ready"), stdin: pw, stderr: io.Discard, authenticate: func(io.Writer) error { calls++; return nil }, deliver: func(io.Writer) error { t.Fatal("ambiguous dialogue delivered business payload"); return nil }}
		for _, chunk := range tc.chunks {
			if _, err := w.Write([]byte(chunk)); err != nil {
				t.Fatal(err)
			}
		}
		if calls != tc.want || w.done != tc.closed {
			t.Fatalf("unexpected authentication count %d for %q", calls, tc.chunks)
		}
		if !tc.closed {
			pw.Close()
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
