package core

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"wingsh/internal/protocol"
)

func TestCredentialFollowPolicySurvivesExecutionChecks(t *testing.T) {
	for _, kind := range []string{"http", "postgres"} {
		for _, secretType := range []string{"text", "password", "token", "api_key", "account_password"} {
			for _, hostAuthorization := range []string{"auto", "temporary"} {
				t.Run(kind+"/"+secretType+"/"+hostAuthorization, func(t *testing.T) {
					policy := "auto"
					if hostAuthorization == "temporary" {
						policy = "confirm"
					}
					h, token, p := secretFixture(t, policy)
					c := h.core
					if hostAuthorization == "temporary" {
						if _, err := c.SetApprovalGrant(h.host.ID, 15); err != nil {
							t.Fatal(err)
						}
					}
					var entry SecretSummary
					var value string
					if secretType == "account_password" {
						entry, value = createLocalTestAccountPassword(t, c, token, p.Environment)
					} else {
						entry, value = createLocalTestSecret(t, c, token, p.Environment, secretType)
					}
					ctx, err := c.authorizeWorkspaceRequest(context.Background(), protocol.Request{Caller: "codex", SessionID: "project-test", SessionToken: token}, entry.Workspace)
					if err != nil {
						t.Fatal(err)
					}
					auth := workspaceAuthorization(ctx)
					operation := protocol.CredentialUse{Kind: kind, Environment: p.Environment, Key: entry.Key, URL: "https://api.example.test/new-target", Method: "POST", Auth: "bearer"}
					if kind == "postgres" {
						operation.URL, operation.User, operation.Statement = "postgresql://db.example.test/isolated", "tester", "SELECT 1"
						operation.Method, operation.Auth = "", ""
					}
					if secretType == "account_password" {
						operation.User = ""
						if kind == "http" {
							operation.Auth = "basic"
						}
					}
					params := protocol.StartParams{WorkspaceID: entry.Workspace, CredentialUse: &operation}
					use, review, err := c.secretAdmission(params, h.host.ID, auth)
					if err != nil || review {
						t.Fatal("follow policy required a separate credential approval", review, err)
					}
					// Pause scheduling so the actual RPC admission can be verified without
					// contacting an external API or database. A detached task then exercises
					// each credential gate with the exact frozen execution from that RPC.
					c.mu.Lock()
					c.jobState.scheduler.scheduling = true
					c.mu.Unlock()
					response := accessRPC(c, token, "jobs.start", protocol.StartParams{ConnectionID: h.connID, CredentialUse: &operation, IdempotencyKey: protocol.ID("credential-policy"), RunTimeoutMS: 3000})
					if !response.OK || response.Data.(protocol.Job).State != "queued" {
						t.Fatal("RPC did not inherit host authorization", response)
					}
					job := response.Data.(protocol.Job)
					if (job.ApprovalGrantID != "") != (hostAuthorization == "temporary") {
						t.Fatal("temporary grant dependence was lost", job.ApprovalGrantID)
					}
					c.mu.Lock()
					original := c.jobState.tasks[job.ID]
					task := &task{secretUse: original.secretUse, workspaceAuthorization: original.workspaceAuthorization, host: original.host, script: original.script, execution: original.execution, job: original.job}
					c.mu.Unlock()
					if _, err := c.Cancel(job.ID, true); err != nil {
						t.Fatal(err)
					}
					c.mu.Lock()
					c.jobState.scheduler.scheduling = false
					c.mu.Unlock()
					task.job.State = "preparing"
					commands := len(h.execLog())
					if err := c.activateSecretUse(task); err != nil {
						t.Fatal("activation rejected automatic credential use", err)
					}
					if err := c.checkSecretTask(task, entry.Key); err != nil {
						t.Fatal("execution reintroduced scope approval", err)
					}
					secret, err := c.openTaskCredential(task, entry.Key)
					if err != nil || !bytes.Equal(secret, []byte(value)) {
						t.Fatal("adapter could not resolve the authorized value", err)
					}
					clear(secret)
					task.job.State = "running"
					if err := c.checkCredentialDispatch(task); err != nil {
						t.Fatal("dispatch rejected automatic credential use", err)
					}
					if len(h.execLog()) != commands || len(c.secretOverview().Entries[0].Locations) != 0 || !use.newScope() {
						t.Fatal("credential check executed SSH commands or retained a target grant")
					}
					if err := c.DecideProjectSecrets(SecretDecision{ID: entry.ID, Version: entry.Version, Action: "policy", Policy: "confirm"}, nil); err != nil {
						t.Fatal(err)
					}
					if err := c.checkCredentialDispatch(task); err == nil {
						t.Fatal("policy change did not invalidate the previous dispatch")
					}
					if _, review, err := c.secretAdmission(params, h.host.ID, auth); err != nil || !review {
						t.Fatal("explicit credential confirmation was ignored", review, err)
					}
					if err := c.DecideProjectSecrets(SecretDecision{ID: entry.ID, Version: entry.Version, Action: "policy", Policy: "deny"}, nil); err != nil {
						t.Fatal(err)
					}
					if _, _, err := c.secretAdmission(params, h.host.ID, auth); err == nil {
						t.Fatal("denied credential admitted")
					}
				})
			}
		}
	}
}

func TestCredentialHTTPTransportAndRevocation(t *testing.T) {
	secret := []byte("synthetic-auth-token")
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+string(secret) {
			t.Error("wrong authentication")
		}
		if r.URL.Path == "/redirect" {
			w.Header().Set("Location", "/must-not-follow")
			w.WriteHeader(302)
			return
		}
		if r.URL.Path == "/large" {
			w.Write([]byte(strings.Repeat("x", protocol.MaxTextFileBytes+1)))
			return
		}
		w.Write([]byte("synthetic response"))
	}))
	defer server.Close()
	p := protocol.CredentialUse{Kind: "http", Environment: "test", Key: "TOKEN", URL: server.URL + "/redirect", Auth: "bearer", Method: "POST"}
	out, unknown, err := credentialHTTP(context.Background(), p, secret, server.Client())
	if err == nil || unknown || calls.Load() != 1 || out.(map[string]any)["status"] != 302 {
		t.Fatal("redirect followed or receipt lost", out, unknown, err)
	}
	p.URL = server.URL + "/large"
	if _, unknown, err = credentialHTTP(context.Background(), p, secret, server.Client()); err == nil || unknown {
		t.Fatal("oversized result accepted")
	}
	p.URL = server.URL + "/ok"
	before := calls.Load()
	ctx := context.WithValue(context.Background(), credentialDispatchKey{}, func() error { return protocol.Fail("PERMISSION_DENIED", "revoked") })
	if _, unknown, err = credentialHTTP(ctx, p, secret, server.Client()); err == nil || unknown || calls.Load() != before {
		t.Fatal("revocation reached target")
	}
	ctx = context.WithValue(context.Background(), credentialDispatchKey{}, func() error { return nil })
	out, unknown, err = credentialHTTP(ctx, p, secret, server.Client())
	if err != nil || unknown || out.(map[string]any)["status"] != 200 {
		t.Fatal(out, unknown, err)
	}
}

func TestCredentialSecretScopesBindEveryInput(t *testing.T) {
	p := protocol.CredentialUse{Kind: "http", Environment: "test", Key: "TOKEN", URL: "https://api.example.test/resource", Auth: "bearer", Method: "POST", Body: "original"}
	target := func(p protocol.CredentialUse) protocol.SecretTarget {
		return (secretChange{Kind: p.Kind, Command: p.Display()}).target(secretReference{})
	}
	original := target(p)
	for _, change := range []func(*protocol.CredentialUse){func(p *protocol.CredentialUse) { p.Body = "changed" }, func(p *protocol.CredentialUse) { p.URL += "?new=1" }, func(p *protocol.CredentialUse) { p.User = "other" }, func(p *protocol.CredentialUse) { p.Method = "DELETE" }, func(p *protocol.CredentialUse) { p.Headers = map[string]string{"X-Request": "changed"} }} {
		next := p
		change(&next)
		if target(next) == original {
			t.Fatal("scope omitted request input")
		}
	}
	legacy := protocol.SecretTarget{Kind: "sudo", Path: "sudo -u root -- /usr/bin/systemctl restart demo"}
	modern := (secretChange{Command: (protocol.SudoExecution{User: "root", Argv: []string{"/usr/bin/systemctl", "restart", "demo"}}).Display()}).target(secretReference{})
	if modern == legacy || original == legacy || original.Kind != "http" {
		t.Fatal("legacy grants expanded")
	}
}
