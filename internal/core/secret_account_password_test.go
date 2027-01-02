package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"wingsh/internal/protocol"
)

func createLocalTestAccountPassword(t *testing.T, c *Core, token, environment string) (SecretSummary, string) {
	t.Helper()
	response := accessRPC(c, token, "secrets.request", protocol.SecretParams{
		Environment: environment, IdempotencyKey: protocol.ID("local-account"),
		Items: []protocol.SecretItem{{Key: "AUTH", Type: "account_password", Purpose: "isolated account authentication"}},
	})
	if !response.OK {
		t.Fatal(response.Error)
	}
	value := SecretAccountPassword{Username: "synthetic-operator", Password: "synthetic-password-\"\\密碼"}
	if err := c.DecideProjectSecrets(SecretDecision{
		ID: response.Data.(protocol.SecretStatus).RequestID, Action: "save",
		Credentials: map[string]SecretAccountPassword{"AUTH": value},
	}, nil); err != nil {
		t.Fatal(err)
	}
	for _, entry := range c.secretOverview().Entries {
		if entry.Key == "AUTH" && entry.Environment == environment {
			raw, _ := json.Marshal(value)
			return entry, string(raw)
		}
	}
	t.Fatal("account entry not saved")
	return SecretSummary{}, ""
}

func TestAccountPasswordLifecycleAndMasking(t *testing.T) {
	c, workspace := secretBundleDevice(t)
	value := SecretAccountPassword{Username: "private-operator", Password: "private-password-\"\\密碼"}
	d := SecretDecision{Action: "create", ID: workspace, Environment: "production", Key: "ACCOUNT", Type: "account_password", Purpose: "business authentication",
		Credentials: map[string]SecretAccountPassword{"ACCOUNT": value}}
	if err := c.DecideProjectSecrets(d, nil); err != nil {
		t.Fatal(err)
	}
	e := c.secretOverview().Entries[0]
	// Reload through encrypted storage before checking the runtime fields.
	if err := c.loadSecrets(); err != nil {
		t.Fatal(err)
	}
	a, err := c.secrets.cipher()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := c.secrets.catalog.find(workspace, "production", "ACCOUNT").open(a)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	got, err := decodeAccountPassword(raw)
	if err != nil || got != value {
		t.Fatal("encrypted pair did not survive reload", err)
	}
	_, stored, err := c.db.SecretCatalog()
	public, _ := json.Marshal(c.secretOverview())
	if err != nil || bytes.Contains(stored, []byte(value.Username)) || bytes.Contains(stored, []byte(value.Password)) || bytes.Contains(public, []byte(value.Username)) || bytes.Contains(public, []byte(value.Password)) {
		t.Fatal("account fields escaped encrypted storage or appeared in metadata")
	}
	guard := c.secrets.guard.Load().projects[workspace]
	for _, field := range []string{value.Username, value.Password, base64.StdEncoding.EncodeToString([]byte(value.Username + ":" + value.Password))} {
		quoted, _ := json.Marshal(field)
		if guard.Mask(field) == field || strings.Contains(guard.Mask(string(quoted)), string(quoted[1:len(quoted)-1])) {
			t.Fatal("account field or encoded authentication escaped masking")
		}
	}
	if err := c.DecideProjectSecrets(SecretDecision{ID: e.ID, Action: "replace", Version: e.Version, Credentials: map[string]SecretAccountPassword{"ACCOUNT": {Password: "incomplete"}}}, nil); err == nil {
		t.Fatal("partial replacement accepted")
	}
	if c.secretOverview().Entries[0].Version != e.Version {
		t.Fatal("failed replacement changed the current version")
	}
	next := SecretAccountPassword{Username: "new-private-operator", Password: "new-private-password"}
	if err := c.DecideProjectSecrets(SecretDecision{ID: e.ID, Action: "replace", Version: e.Version, Credentials: map[string]SecretAccountPassword{"ACCOUNT": next}}, nil); err != nil {
		t.Fatal(err)
	}
	if c.secretOverview().Entries[0].Version != e.Version+1 {
		t.Fatal("account rotation was not atomic")
	}
	if err := c.DecideProjectSecrets(SecretDecision{ID: e.ID, Action: "replace", Version: e.Version, Credentials: map[string]SecretAccountPassword{"ACCOUNT": value}}, nil); err == nil {
		t.Fatal("stale account replacement accepted")
	}
	if err := c.DecideProjectSecrets(SecretDecision{ID: e.ID, Action: "delete", Version: e.Version + 1}, nil); err != nil || len(c.secretOverview().Entries) != 0 {
		t.Fatal("account deletion did not remove the whole pair", err)
	}
}

func TestAccountPasswordRejectsIncompleteAndAmbiguousValues(t *testing.T) {
	for _, raw := range []string{
		`{}`, `{"username":"operator"}`, `{"username":"operator","password":""}`,
		`{"username":" ","password":"pass"}`, `{"username":"line\nbreak","password":"pass"}`,
		`{"username":"operator","password":"a\u0000b"}`, `{"username":"operator","password":"pass","extra":"x"}`,
		`{"username":"operator","username":"other","password":"pass"}`,
		`{"username":"operator","password":"pass","Password":"other"}`,
		`{"username":"` + strings.Repeat("x", 1025) + `","password":"pass"}`,
		`{"username":"operator","password":"` + strings.Repeat("x", 16385) + `"}`,
	} {
		if validSecretValue("account_password", []byte(raw)) {
			t.Fatal("invalid account value accepted")
		}
	}
	c, workspace := secretBundleDevice(t)
	for _, d := range []SecretDecision{
		{Values: map[string]string{"ACCOUNT": `{"username":"operator","password":"pass"}`}},
		{Credentials: map[string]SecretAccountPassword{"OTHER": {Username: "operator", Password: "pass"}}},
		{Credentials: map[string]SecretAccountPassword{"ACCOUNT": {Username: "invalid-\xff", Password: "pass"}}},
		{Credentials: map[string]SecretAccountPassword{"ACCOUNT": {Username: "operator", Password: "invalid-\xff"}}},
		{Values: map[string]string{"ACCOUNT": "pass"}, Credentials: map[string]SecretAccountPassword{"ACCOUNT": {Username: "operator", Password: "pass"}}},
	} {
		d.ID, d.Action, d.Environment, d.Key, d.Type, d.Purpose = workspace, "create", "test", "ACCOUNT", "account_password", "authentication"
		if c.DecideProjectSecrets(d, nil) == nil || len(c.secretOverview().Entries) != 0 {
			t.Fatal("ambiguous input was stored")
		}
	}
}

func TestAccountPasswordClientsUseBothFields(t *testing.T) {
	value := SecretAccountPassword{Username: "private-operator", Password: "test-pass-\"\\密碼"}
	raw, _ := json.Marshal(value)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		username, password, ok := r.BasicAuth()
		if !ok || username != value.Username || password != value.Password {
			t.Error("adapter did not authenticate with the saved pair")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	p := protocol.CredentialUse{Kind: "http", Auth: "basic", Method: "GET", URL: server.URL, Environment: "test", Key: "ACCOUNT"}
	out, unknown, err := credentialHTTP(context.Background(), p, raw, server.Client())
	if err != nil || unknown || calls.Load() != 1 || out.(map[string]any)["status"] != http.StatusNoContent {
		t.Fatal("Basic account authentication failed", unknown, err)
	}
	blocked := context.WithValue(context.Background(), credentialDispatchKey{}, func() error { return secretDenied() })
	if _, unknown, err := credentialHTTP(blocked, p, raw, server.Client()); err == nil || unknown || calls.Load() != 1 {
		t.Fatal("revoked account reached HTTP server")
	}
	p.Kind, p.URL, p.Auth, p.Method, p.Statement = "postgres", "postgresql://db.example.test/app", "", "", "SELECT 1"
	cfg, err := postgresCredentialConfig(p, raw)
	if err != nil || cfg.User != value.Username || cfg.Password != value.Password {
		t.Fatal("PostgreSQL did not resolve the saved pair", err)
	}
	if cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName != "db.example.test" {
		t.Fatal("account adapter changed TLS verification")
	}
}

func TestAccountPasswordIsAuthenticationOnly(t *testing.T) {
	h, token, p := secretFixture(t, "auto")
	c := h.core
	entry, _ := createLocalTestAccountPassword(t, c, token, p.Environment)
	ctx, err := c.authorizeWorkspaceRequest(context.Background(), protocol.Request{Caller: "codex", SessionID: "project-test", SessionToken: token}, entry.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []protocol.CredentialUse{
		{Kind: "http", Auth: "bearer", Method: "GET", URL: "https://api.example.test"},
		{Kind: "http", Auth: "basic", User: "other", Method: "GET", URL: "https://api.example.test"},
		{Kind: "postgres", User: "other", URL: "postgresql://db.example.test/app", Statement: "SELECT 1"},
	} {
		op.Environment, op.Key = p.Environment, entry.Key
		if _, _, err := c.secretAdmission(protocol.StartParams{WorkspaceID: entry.Workspace, CredentialUse: &op}, h.host.ID, workspaceAuthorization(ctx)); err == nil {
			t.Fatal("account identity was overridden or used as a token")
		}
	}
	file := protocol.SecretParams{HostID: h.host.ID, Environment: p.Environment, ConnectionID: h.connID, IdempotencyKey: "account-file", Path: p.Items[0].Target.Path, From: entry.Key}
	if response := accessRPC(c, token, "secrets.apply", file); response.OK {
		t.Fatal("account was accepted for implicit file deployment")
	}
	sudo := protocol.StartParams{WorkspaceID: entry.Workspace, SudoSecret: entry.Key, SudoEnvironment: p.Environment, Sudo: &protocol.SudoExecution{User: "root", Argv: []string{"/usr/bin/true"}}}
	if _, _, err := c.secretAdmission(sudo, h.host.ID, workspaceAuthorization(ctx)); err == nil {
		t.Fatal("whole account JSON was accepted as sudo password")
	}
}

func TestAccountPasswordChangesInvalidateFrozenUse(t *testing.T) {
	for _, action := range []string{"replace", "revoke", "delete"} {
		t.Run(action, func(t *testing.T) {
			h, token, p := secretFixture(t, "auto")
			c := h.core
			entry, value := createLocalTestAccountPassword(t, c, token, p.Environment)
			operation := protocol.CredentialUse{Kind: "http", Auth: "basic", Method: "GET", URL: "https://api.example.test", Environment: p.Environment, Key: entry.Key}
			c.mu.Lock()
			c.jobState.scheduler.scheduling = true
			c.mu.Unlock()
			response := accessRPC(c, token, "jobs.start", protocol.StartParams{ConnectionID: h.connID, CredentialUse: &operation, IdempotencyKey: protocol.ID("account-change"), RunTimeoutMS: 3000})
			if !response.OK || response.Data.(protocol.Job).State != "queued" {
				t.Fatal("automatic account use required approval", response.Error)
			}
			job := response.Data.(protocol.Job)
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
			if err := c.activateSecretUse(task); err != nil {
				t.Fatal(err)
			}
			task.job.State = "running"
			if err := c.checkCredentialDispatch(task); err != nil {
				t.Fatal(err)
			}
			pair, err := decodeAccountPassword([]byte(value))
			if err != nil {
				t.Fatal(err)
			}
			public, _ := json.Marshal([]any{task.execution, task.secretUse, task.job})
			if bytes.Contains(public, []byte(pair.Username)) || bytes.Contains(public, []byte(pair.Password)) {
				t.Fatal("frozen task retained account fields")
			}
			d := SecretDecision{ID: entry.ID, Version: entry.Version, Action: action}
			if action == "replace" {
				d.Credentials = map[string]SecretAccountPassword{entry.Key: {Username: "next-operator", Password: "next-password"}}
			}
			if err := c.DecideProjectSecrets(d, nil); err != nil {
				t.Fatal(err)
			}
			if c.checkCredentialDispatch(task) == nil {
				t.Fatal("changed account did not invalidate frozen dispatch")
			}
			if raw, err := c.openTaskCredential(task, entry.Key); err == nil || len(raw) != 0 {
				t.Fatal("changed account was resolved using an old receipt")
			}
			for _, field := range []string{pair.Username, pair.Password} {
				if c.secrets.filter(h.host.ID).Mask(field) == field {
					t.Fatal("previous account fields lost echo protection")
				}
			}
		})
	}
}

func TestAccountPasswordBundleRoundTrip(t *testing.T) {
	source, workspace := secretBundleDevice(t)
	target, dest := secretBundleDevice(t)
	value := SecretAccountPassword{Username: "bundle-private-user", Password: "bundle-private-password"}
	if err := source.DecideProjectSecrets(SecretDecision{ID: workspace, Action: "create", Environment: "test", Key: "ACCOUNT", Type: "account_password", Purpose: "business authentication", Credentials: map[string]SecretAccountPassword{"ACCOUNT": value}}, nil); err != nil {
		t.Fatal(err)
	}
	e := source.secretOverview().Entries[0]
	password := "isolated-bundle-password"
	sealed, err := source.ExportSecretBundle(workspace, "test", []SecretBundleSelection{{Key: e.Key, ID: e.ID, Version: e.Version}}, password)
	if err != nil || bytes.Contains(sealed, []byte(value.Username)) || bytes.Contains(sealed, []byte(value.Password)) {
		t.Fatal("account bundle export failed or disclosed plaintext", err)
	}
	path := writeBundle(t, sealed)
	preview, err := target.PreviewSecretBundle(path, password)
	public, _ := json.Marshal(preview)
	if err != nil || len(preview.Items) != 1 || preview.Items[0].Type != "account_password" || bytes.Contains(public, []byte(value.Username)) || bytes.Contains(public, []byte(value.Password)) {
		t.Fatal("account preview failed or disclosed fields", err)
	}
	if count, err := target.ImportSecretBundle(path, password, preview.Digest, dest, "production", []SecretBundleSelection{{Key: "ACCOUNT"}}); err != nil || count != 1 {
		t.Fatal("account import failed", err)
	}
	a, err := target.secrets.cipher()
	if err != nil {
		t.Fatal(err)
	}
	entry := target.secrets.catalog.find(dest, "production", "ACCOUNT")
	raw, err := entry.open(a)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	got, err := decodeAccountPassword(raw)
	if err != nil || got != value || len(entry.Grants) != 0 {
		t.Fatal("import changed account fields or carried grants", err)
	}
}
