package core

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func secretFixture(t *testing.T, policy string) (*sftpTestHarness, string, protocol.SecretParams) {
	t.Helper()
	h := startSFTPLoopbackWithExec(t, policy, 3, localAgentlessExec)
	c := h.core
	key := make([]byte, 32)
	rand.Read(key)
	c.secrets.key = func(string, bool) (cipher.AEAD, error) { return credential.Cipher(key) }
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "payment", HostIDs: []string{h.host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("e", 64)
	grantAccess(t, c, token, w.ID, t.TempDir())
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	p := protocol.SecretParams{HostID: h.host.ID, Environment: "production", IdempotencyKey: "request-1", Items: []protocol.SecretItem{
		{Key: "API_KEY", Type: "text", Purpose: "payments", Target: protocol.SecretTarget{Kind: "env", Field: "SHOP_TOKEN", Path: filepath.Join(dir, ".env")}},
		{Key: "PAY_PEM", Type: "file", Purpose: "merchant", Target: protocol.SecretTarget{Kind: "file", Path: filepath.Join(dir, "sign.pem")}},
	}}
	return h, token, p
}
func provisionTestSecrets(t *testing.T, c *Core, token string, p protocol.SecretParams) (string, []byte) {
	t.Helper()
	r := accessRPC(c, token, "secrets.request", p)
	if !r.OK {
		t.Fatal(r.Error)
	}
	id := r.Data.(protocol.SecretStatus).RequestID
	replay := accessRPC(c, token, "secrets.request", p)
	if !replay.OK || replay.Data.(protocol.SecretStatus).RequestID != id || len(c.secretOverview().Requests) != 1 {
		t.Fatal("request replay created duplicates")
	}
	value := protocol.ID("canary")
	file := []byte("-----BEGIN PRIVATE KEY-----\n" + protocol.ID("payload") + "\n-----END PRIVATE KEY-----\n")
	if err := c.DecideProjectSecrets(SecretDecision{ID: id, Action: "allow", Values: map[string]string{"API_KEY": value}}, map[string][]byte{"PAY_PEM": file}); err != nil {
		t.Fatal(err)
	}
	if err := c.DecideProjectSecrets(SecretDecision{ID: id, Action: "allow"}, nil); err == nil {
		t.Fatal("accepted stale decision")
	}
	return value, file
}
func TestProjectSecretBoundary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	h, token, p := secretFixture(t, "auto")
	c := h.core
	value, file := provisionTestSecrets(t, c, token, p)
	path := p.Items[0].Target.Path
	args := protocol.SecretParams{HostID: h.host.ID, Environment: p.Environment}
	r := accessRPC(c, token, "secrets.list", args)
	if !r.OK || len(r.Data.(protocol.SecretStatus).Items) != 2 {
		t.Fatal("list failed", r.Error)
	}
	snap, err := c.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{r, snap} {
		b, _ := json.Marshal(v)
		if bytes.Contains(b, []byte(value)) || bytes.Contains(b, file) {
			t.Fatal("plaintext in snapshot or RPC")
		}
	}
	if r = accessRPC(c, token, "secrets.get", args); r.OK {
		t.Fatal("AI got read access")
	}
	if r = accessRPC(c, token, "secrets.request", map[string]any{"host_id": p.HostID, "value": value}); r.OK || strings.Contains(r.Error.Message, value) {
		t.Fatal("raw value accepted or echoed")
	}
	if r = accessRPC(c, token, "file.read", protocol.FileParams{Path: path, ConnectionID: h.connID}); r.OK || r.Error.Code != "PERMISSION_DENIED" {
		t.Fatal("protected read was not blocked", r.Error)
	}
	args.Environment = "testing"
	if r = accessRPC(c, token, "secrets.list", args); !r.OK || len(r.Data.(protocol.SecretStatus).Items) != 0 {
		t.Fatal("environment leak")
	}
	args.Environment = p.Environment
	args.IdempotencyKey = "write-1"
	args.Path = path
	args.ConnectionID = h.connID
	args.Fields = map[string]string{"OTHER": "API_KEY"}
	entry := c.secretOverview().Entries[0]
	if err := c.DecideProjectSecrets(SecretDecision{ID: entry.ID, Version: entry.Version, Action: "policy", Policy: "deny"}, nil); err != nil {
		t.Fatal(err)
	}
	if r = accessRPC(c, token, "secrets.apply", args); r.OK || r.Error.Code != "PERMISSION_DENIED" {
		t.Fatal("denied secret accepted on auto host", r.Error)
	}
	if err := c.DecideProjectSecrets(SecretDecision{ID: entry.ID, Version: entry.Version, Action: "policy", Policy: "follow"}, nil); err != nil {
		t.Fatal(err)
	}
	_, b, err := c.db.SecretCatalog()
	if err != nil || bytes.Contains(b, []byte(value)) {
		t.Fatal("catalog not separately sealed")
	}
	if err = c.loadSecrets(); err != nil {
		t.Fatal(err)
	}
	if f := c.secrets.filter(p.HostID); f == nil || strings.Contains(f.Mask(value), value) {
		t.Fatal("restart lost protection")
	}
	e := c.secretOverview().Entries[0]
	if err := c.DecideProjectSecrets(SecretDecision{ID: e.ID, Version: e.Version, Action: "replace", Values: map[string]string{e.Key: "next-value"}}, nil); err != nil {
		t.Fatal(err)
	}
	if f := c.secrets.filter(p.HostID); f.Mask(value) == value || f.Mask("next-value") == "next-value" {
		t.Fatal("rotation lost protection")
	}
	if err := c.DecideProjectSecrets(SecretDecision{ID: e.ID, Version: e.Version + 1, Action: "revoke"}, nil); err != nil {
		t.Fatal(err)
	}
	if r = accessRPC(c, token, "secrets.list", p); !r.OK {
		t.Fatal(r.Error)
	}
	revoked := r.Data.(protocol.SecretStatus)
	if revoked.State != "revoked" || revoked.TargetGranted == nil || *revoked.TargetGranted {
		t.Fatal("partial revocation did not invalidate target", revoked)
	}
	args.Fields = map[string]string{"SHOP_TOKEN": "API_KEY"}
	if err := c.DecideProjectSecrets(SecretDecision{ID: e.ID, Version: e.Version + 1, Action: "policy", Policy: "deny"}, nil); err != nil {
		t.Fatal(err)
	}
	if r = accessRPC(c, token, "secrets.apply", args); r.OK {
		t.Fatal("denied key reused after revocation")
	}
	c.secrets.key = func(string, bool) (cipher.AEAD, error) { return nil, secretLocked() }
	if err = c.loadSecrets(); err != nil {
		t.Fatal(err)
	}
	if r = accessRPC(c, token, "secrets.list", protocol.SecretParams{HostID: p.HostID, Environment: p.Environment}); r.OK || r.Error.Code != "SECRETS_LOCKED" {
		t.Fatal("missing key not blocked")
	}
}
func TestProjectSecretSFTP(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux SFTP metadata checks")
	}
	h, token, p := secretFixture(t, "confirm")
	c := h.core
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	value, file := provisionTestSecrets(t, c, token, p)
	for _, i := range p.Items {
		params := protocol.SecretParams{Environment: p.Environment, HostID: h.host.ID, ConnectionID: h.connID, Path: i.Target.Path, IdempotencyKey: protocol.ID("key")}
		want := file
		if i.Type == "text" {
			if err := os.WriteFile(params.Path, []byte("# saved\r\nOTHER=123\r\nSHOP_TOKEN=old\r\n"), 0600); err != nil {
				t.Fatal(err)
			}
			want = []byte("# saved\r\nOTHER=123\r\nSHOP_TOKEN=" + value + "\r\n")
			params.Fields = map[string]string{"SHOP_TOKEN": i.Key}
		} else {
			params.From = i.Key
		}
		r := accessRPC(c, token, "secrets.apply", params)
		if !r.OK {
			t.Fatal("apply", r.Error)
		}
		j := r.Data.(protocol.Job)
		if j.State != "pending_approval" {
			t.Fatal("expected approval")
		}
		details, err := c.Details(j.ID)
		if err != nil || details.SecretReview == nil || details.SecretReview.Path != params.Path || details.FileAfter != "" {
			t.Fatal("review", err)
		}
		done := approveFile(t, c, j)
		if done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
			t.Fatal("commit", done.State, done.Error)
		}
		got, err := os.ReadFile(params.Path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("remote bytes differ", err)
		}
		meta, err := os.Stat(params.Path)
		if err != nil || meta.Mode().Perm() != 0600 {
			t.Fatal("mode", err)
		}
		rec, err := c.db.FileRecord(j.FileApply.ChangeID)
		if err != nil || len(rec.Before)+len(rec.Candidate) > 0 {
			t.Fatal("ordinary backup contains plaintext", err)
		}
		page, err := c.Output(protocol.ListParams{ID: j.ID}, false)
		if err != nil {
			t.Fatal(err)
		}
		audit, _ := json.Marshal([]any{done, page, details})
		if bytes.Contains(audit, want) || bytes.Contains(audit, []byte(fileHash(want))) || bytes.Contains(audit, []byte(value)) {
			t.Fatal("receipt leak")
		}
		replay := accessRPC(c, token, "secrets.apply", params)
		if !replay.OK || replay.Data.(protocol.Job).ID != j.ID {
			t.Fatal("duplicate apply", replay.Error)
		}
		if _, err := c.FileRead(context.Background(), protocol.FileParams{Path: params.Path, ConnectionID: h.connID}, false); err == nil {
			t.Fatal("readback")
		}
	}
	// Exercise the actual SSH stdout path with synthetic values, not just
	// file.read or the standalone matcher. The desktop path skips normal privacy.
	echo, err := c.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "echo-guard", Cwd: filepath.Dir(p.Items[0].Target.Path), Script: "cat .env sign.pem"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if done := approveFile(t, c, echo); done.State != "succeeded" {
		t.Fatal("echo command failed", done.State)
	}
	for _, gui := range []bool{true, false} {
		page, err := c.Output(protocol.ListParams{ID: echo.ID}, gui)
		if err != nil {
			t.Fatal(err)
		}
		var visible strings.Builder
		for _, e := range page.Events {
			visible.WriteString(e.Text)
		}
		text := visible.String()
		if !strings.Contains(text, "[protected]") || strings.Contains(text, value) || strings.Contains(text, strings.Split(string(file), "\n")[1]) {
			t.Fatal("unexpected secret projection")
		}
	}
	if _, err = c.Output(protocol.ListParams{ID: echo.ID, Raw: true}, false); err == nil {
		t.Fatal("raw job output was exposed")
	}
}
func TestProjectSecretDotenv(t *testing.T) {
	values := map[string][]byte{"TOKEN": []byte("example-key"), "DB": []byte("new")}
	got, e := setSecretFields([]byte("# comment\r\nPORT=1\r\nDB=old"), values)
	if e != nil || string(got) != "# comment\r\nPORT=1\r\nDB=new\r\nTOKEN=example-key\r\n" {
		t.Fatal("unexpected edit", e)
	}
	for _, in := range []string{"DB=1\nDB=2\n", "DB=$(other)", "DB=\"$hello\"", "DB=x\rY=3"} {
		if _, e = setSecretFields([]byte(in), values); e == nil {
			t.Fatal("accepted ambiguous input")
		}
	}
	values["DB"] = []byte("bad\nline")
	if _, e = setSecretFields(nil, values); e == nil {
		t.Fatal("accepted newline")
	}
}

func TestProjectSecretIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX paths")
	}
	h, token, p := secretFixture(t, "auto")
	c := h.core
	other, err := c.SaveWorkspace(WorkspaceInput{Name: "other", HostIDs: []string{p.HostID}})
	if err != nil {
		t.Fatal(err)
	}
	otherToken := strings.Repeat("f", 64)
	grantAccess(t, c, otherToken, other.ID, t.TempDir())
	local := SecretDecision{Action: "create", ID: other.ID, Environment: "production", Key: "API_KEY", Purpose: "local", Type: "text", Values: map[string]string{"API_KEY": protocol.ID("local")}}
	if err = c.DecideProjectSecrets(local, nil); err != nil {
		t.Fatal(err)
	}
	if err = c.DecideProjectSecrets(local, nil); err == nil {
		t.Fatal("overwrote local secret")
	}
	original := p
	original.IdempotencyKey = "first-request"
	first := accessRPC(c, token, "secrets.request", original)
	if !first.OK || first.Data.(protocol.SecretStatus).State != "pending" {
		t.Fatal("missing initial approval", first.Error)
	}
	value, _ := provisionTestSecrets(t, c, token, p)
	r := accessRPC(c, token, "secrets.request", p)
	if !r.OK || r.Data.(protocol.SecretStatus).State != "ready" {
		t.Fatal("approved request not ready", r.Error)
	}
	params := protocol.SecretParams{RequestID: r.Data.(protocol.SecretStatus).RequestID, HostID: p.HostID, Environment: p.Environment}
	already := p
	already.IdempotencyKey = "already-granted"
	for _, test := range []struct {
		method string
		args   protocol.SecretParams
		id     string
	}{
		{"secrets.list", original, params.RequestID},
		{"secrets.list", p, first.Data.(protocol.SecretStatus).RequestID},
		{"secrets.request", already, ""},
	} {
		res := accessRPC(c, token, test.method, test.args)
		if !res.OK {
			t.Fatal(res.Error)
		}
		v := res.Data.(protocol.SecretStatus)
		if v.Scope != "exact_target" || v.TargetGranted == nil || !*v.TargetGranted || v.RequestID != test.id {
			t.Fatal(v)
		}
	}
	// Immediate grants don't persist a new request. Never invent a receipt.
	if res := accessRPC(c, token, "secrets.list", already); res.OK || res.Error.Code != "NOT_FOUND" {
		t.Fatal(res)
	}
	wrong := p
	wrong.Items = append([]protocol.SecretItem(nil), p.Items...)
	wrong.Items[0].Target.Field = "UNRELATED"
	if res := accessRPC(c, token, "secrets.list", wrong); res.OK || res.Error.Code != "NOT_FOUND" {
		t.Fatal(res)
	}
	if r = accessRPC(c, otherToken, "secrets.list", p); r.OK || r.Error.Code != "NOT_FOUND" {
		t.Fatal("cross-project merged key lookup", r.Error)
	}
	if r = accessRPC(c, otherToken, "secrets.list", params); r.OK {
		t.Fatal("cross-project request leak")
	}
	if r = accessRPC(c, token, "secrets.list", params); !r.OK || r.Data.(protocol.SecretStatus).State != "ready" {
		t.Fatal("request id lookup failed", r.Error)
	}
	params.RequestID = ""
	r = accessRPC(c, otherToken, "secrets.list", params)
	if !r.OK {
		t.Fatal(r.Error)
	}
	items := r.Data.(protocol.SecretStatus).Items
	if len(items) != 1 || items[0].Purpose != "local" || items[0].Status != "configured" {
		t.Fatal("cross-project grant leak")
	}
	if r = accessRPC(c, otherToken, "file.read", protocol.FileParams{Path: p.Items[0].Target.Path, ConnectionID: h.connID}); r.OK {
		t.Fatal("shared host read bypass")
	}
	entry := c.secretOverview().Entries[1]
	if c.DeleteWorkspace(entry.Workspace) == nil || c.DeleteWorkspace(other.ID) == nil {
		t.Fatal("deleted a workspace with active secrets")
	}
	if _, err = c.SaveWorkspace(WorkspaceInput{ID: entry.Workspace, Name: "payment"}); err == nil {
		t.Fatal("removed a bound host")
	}
	key := c.secrets.key
	c.secrets.key = func(string, bool) (cipher.AEAD, error) { return credential.Cipher(make([]byte, 32)) }
	del := SecretDecision{ID: entry.ID, Version: entry.Version, Action: "delete"}
	if err = c.DecideProjectSecrets(del, nil); err == nil || asError(err).Code != "SECRETS_LOCKED" {
		t.Fatal("accepted substituted key")
	}
	c.secrets.key = key
	if err = c.DecideProjectSecrets(del, nil); err != nil {
		t.Fatal(err)
	}
	if c.secrets.filter(p.HostID).Mask(value) == value || !c.secrets.protected(p.HostID, p.Items[0].Target.Path) {
		t.Fatal("deletion lost echo protection")
	}
	if err = c.loadSecrets(); err != nil || c.secrets.locked() || c.secrets.filter(p.HostID).Mask(value) == value {
		t.Fatal("lost protection after reopening")
	}
}

func TestProjectSecretPendingRevocation(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux SFTP metadata checks")
	}
	h, token, p := secretFixture(t, "confirm")
	c := h.core
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	provisionTestSecrets(t, c, token, p)
	entry := c.secretOverview().Entries[1]
	params := protocol.SecretParams{Environment: p.Environment, HostID: p.HostID, ConnectionID: h.connID, Path: p.Items[1].Target.Path, IdempotencyKey: protocol.ID("key"), From: entry.Key}
	r := accessRPC(c, token, "secrets.apply", params)
	if !r.OK || r.Data.(protocol.Job).State != "pending_approval" {
		t.Fatal("expected pending secret task", r.Error)
	}
	job := r.Data.(protocol.Job)
	if err := c.DecideProjectSecrets(SecretDecision{ID: entry.ID, Action: "revoke", Version: entry.Version}, nil); err != nil {
		t.Fatal(err)
	}
	if done := approveFile(t, c, job); done.Started || done.State != "failed" {
		t.Fatal("stale approval executed", done.State)
	}
	if _, err := os.Stat(params.Path); !os.IsNotExist(err) {
		t.Fatal("revoked write touched destination")
	}
}
