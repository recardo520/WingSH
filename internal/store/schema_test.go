package store

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func TestCurrentSchemaReopensWithoutChangingConfiguration(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{5}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	config, err := s.AppPrivacy()
	if err != nil {
		t.Fatal(err)
	}
	config.CustomTerms = []string{"fixture-private-value"}
	config, err = s.SaveAppPrivacy(config)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.AppPrivacy()
	if err != nil || got.Revision != config.Revision || len(got.CustomTerms) != 1 || got.CustomTerms[0] != config.CustomTerms[0] {
		t.Fatal("reopen changed configuration", err)
	}
}

func TestWorkspaceGrantSchemaUpgradePreservesSessionsAndConfiguration(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{6}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SaveWorkspace(protocol.Workspace{ID: "existing", Name: "existing"}); err != nil {
		t.Fatal(err)
	}
	grant := WorkspaceSession{TokenHash: "hash", SessionID: "session", Caller: "codex", WorkspaceID: "existing", Generation: 1}
	if err = s.SaveWorkspaceSession(grant); err != nil {
		t.Fatal(err)
	}
	config, err := s.AppPrivacy()
	if err != nil {
		t.Fatal(err)
	}
	config.CustomTerms = []string{"preserved-private-term"}
	config, err = s.SaveAppPrivacy(config)
	if err != nil {
		t.Fatal(err)
	}
	// Reconstruct the previous schema while keeping real encrypted rows.
	if _, err = s.db.Exec("ALTER TABLE workspace_sessions DROP COLUMN generation; UPDATE app_schema SET version=1"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.WorkspaceSession(grant.TokenHash); err != nil || got != grant {
		t.Fatal("upgrade changed the existing session", got, err)
	}
	if got, err := s.AppPrivacy(); err != nil || got.Revision != config.Revision || len(got.CustomTerms) != 1 || got.CustomTerms[0] != config.CustomTerms[0] {
		t.Fatal("upgrade changed privacy settings", err)
	}
	var version int
	if err := s.read.QueryRow("SELECT version FROM app_schema").Scan(&version); err != nil || version != schemaVersion {
		t.Fatal("upgrade did not advance schema version", version, err)
	}
}

func TestWorkspaceGrantSchemaUpgradeRollsBackOnStartupFailure(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{6}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("ALTER TABLE workspace_sessions DROP COLUMN generation; UPDATE app_schema SET version=1; DELETE FROM app_privacy"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(dir, aead); err == nil {
		reopened.Close()
		t.Fatal("invalid privacy state accepted")
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, columns int
	if err := db.QueryRow("SELECT version FROM app_schema").Scan(&version); err != nil || version != 1 {
		t.Fatal("failed startup committed schema version", version, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM pragma_table_info('workspace_sessions') WHERE name='generation'").Scan(&columns); err != nil || columns != 0 {
		t.Fatal("failed startup partially committed migration", columns, err)
	}
}

func TestSchemaRejectsUnrecognizedDatabaseWithoutRewritingIt(t *testing.T) {
	for _, layout := range []string{"CREATE TABLE fixture(value TEXT); INSERT INTO fixture VALUES('keep');", "CREATE TABLE app_schema(version INTEGER); INSERT INTO app_schema VALUES(999); CREATE TABLE fixture(value TEXT); INSERT INTO fixture VALUES('keep');"} {
		t.Run(layout[:20], func(t *testing.T) {
			dir := t.TempDir()
			db, err := sql.Open("sqlite", filepath.Join(dir, "wingsh.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec(layout); err != nil {
				t.Fatal(err)
			}
			aead, err := credential.Cipher(bytes.Repeat([]byte{5}, 32))
			if err != nil {
				t.Fatal(err)
			}
			if s, err := Open(dir, aead); err == nil {
				s.Close()
				t.Fatal("unrecognized layout accepted")
			}
			var value string
			if err = db.QueryRow("SELECT value FROM fixture").Scan(&value); err != nil || value != "keep" {
				t.Fatal("opening rewrote user data", err)
			}
		})
	}
}

func TestProjectSecretSchemaUpgrade(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("DROP TABLE project_secrets; UPDATE app_schema SET version=2"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if id, data, err := s.SecretCatalog(); err != nil || id != "" || data != nil {
		t.Fatal("upgrade must not create a key", err)
	}
	if err = s.SaveSecretCatalog("first", []byte("sealed-catalog"), protocol.Activity{Method: "secrets.save"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE project_secrets SET account='second'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.SecretCatalog(); err == nil {
		t.Fatal("catalog account substitution was accepted")
	}
}

func TestProxyUpgradeEncryptionAndRollback(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{5}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	h := protocol.Host{ID: "fixture", Name: "existing", Address: "localhost", Port: 22, Policy: "deny"}
	if err = s.SaveHost(h); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("DROP TABLE host_proxies; UPDATE app_schema SET version=3"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old, err := s.Host(h.ID)
	if err != nil || old.Name != h.Name || old.ProxyVersion != "" {
		t.Fatal("legacy route changed", err)
	}
	h.ProxyVersion = protocol.ID("proxy1")
	data := []byte("local-proxy-fixture-sensitive-arguments")
	mutation := &HostCredentialMutation{ProxyConfig: data, ProxyVersion: h.ProxyVersion}
	if err = s.SaveHostWithCredentials(h, nil, nil, mutation); err != nil {
		t.Fatal(err)
	}
	var sealed, body []byte
	if err = s.db.QueryRow("SELECT config_cipher,body FROM host_proxies JOIN hosts ON hosts.id=host_id").Scan(&sealed, &body); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, data) || bytes.Contains(body, data) {
		t.Fatal("plaintext proxy persisted")
	}
	previous := h.ProxyVersion
	h.ProxyVersion = protocol.ID("proxy1")
	mutation.ProxyVersion = h.ProxyVersion
	invalid := []string{"not-a-workspace"}
	if err = s.SaveHostWithCredentials(h, &invalid, nil, mutation); err == nil {
		t.Fatal("invalid workspace accepted")
	}
	plain, err := s.HostProxy(h.ID, previous)
	if err != nil || !bytes.Equal(data, plain) {
		t.Fatal("failed edit destroyed proxy", err)
	}
}

func TestKubeUpgradeAndRestoredConnectionSnapshot(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	if err = s.SaveWorkspace(protocol.Workspace{ID: "ws", Name: "original"}); err != nil {
		t.Fatal(err)
	}
	h := protocol.Host{ID: "h", Name: "proxy", Address: "localhost", Port: 22, Policy: "deny"}
	h.ProxyVersion = protocol.ID("proxy1")
	proxy := []byte("proxy-config-fixture")
	if err = s.SaveHostWithCredentials(h, nil, nil, &HostCredentialMutation{ProxyConfig: proxy, ProxyVersion: h.ProxyVersion}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("DROP TABLE kube_scales; DROP TABLE kube_bindings; UPDATE app_schema SET version=4"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	b := protocol.KubeBinding{ID: "cluster", Context: "shop", WorkspaceID: "ws", Namespaces: []string{"demo"}, ReadPolicy: "deny", LogPolicy: "deny", ScalePolicy: "deny", TerminalPolicy: "deny", MutationPolicy: "deny"}
	secret := []byte("fixture-private-cluster-data")
	if err = s.SaveKubeBinding(b, secret); err != nil {
		t.Fatal(err)
	}
	restored := t.TempDir()
	backup := filepath.Join(restored, "wingsh.db")
	if _, err = s.db.Exec("VACUUM INTO ?", backup); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(backup)
	if err != nil || bytes.Contains(raw, secret) || bytes.Contains(raw, proxy) {
		t.Fatal("backup missing or plaintext configuration found", err)
	}
	copyDB, err := Open(restored, aead)
	if err != nil {
		t.Fatal(err)
	}
	defer copyDB.Close()
	if got, err := copyDB.HostProxy(h.ID, h.ProxyVersion); err != nil || !bytes.Equal(got, proxy) {
		t.Fatal("lost proxy configuration", err)
	}
	if got, err := copyDB.KubeConfig(b.WorkspaceID, b.ID); err != nil || !bytes.Equal(got, secret) {
		t.Fatal("lost cluster configuration", err)
	}
	bindings, err := copyDB.KubeBindings(b.WorkspaceID)
	if err != nil || len(bindings) != 1 || bindings[0].ReadPolicy != "deny" || bindings[0].LogPolicy != "deny" || bindings[0].ScalePolicy != "deny" || bindings[0].TerminalPolicy != "deny" || bindings[0].MutationPolicy != "deny" {
		t.Fatal("restored access policy changed", err)
	}
}
