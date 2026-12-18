package store

import (
	"bytes"
	"database/sql"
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
