package store

import (
	"bytes"
	"testing"
	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func TestWorkspaceSessionGrantSurvivesRestartAndRevocation(t *testing.T) {
	dir := t.TempDir()
	cipher, err := credential.Cipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, cipher)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			_ = s.Close()
		}
	}()
	w := protocol.Workspace{ID: "project", Name: "project"}
	if err = s.SaveWorkspace(w); err != nil {
		t.Fatal(err)
	}
	grant := WorkspaceSession{TokenHash: "hash-not-token", SessionID: "session", Caller: "codex", WorkspaceID: w.ID, Generation: 1}
	if err = s.SaveWorkspaceSession(grant); err != nil {
		t.Fatal(err)
	}
	reopen := func() {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = nil
		var err error
		s, err = Open(dir, cipher)
		if err != nil {
			t.Fatal(err)
		}
	}
	reopen()
	if got, err := s.WorkspaceSession(grant.TokenHash); err != nil || got != grant {
		t.Fatal("grant not persisted", got, err)
	}
	if err = s.RevokeWorkspaceSessions(w.ID); err != nil {
		t.Fatal(err)
	}
	reopen()
	got, err := s.WorkspaceSession(grant.TokenHash)
	if err != nil || !got.Revoked {
		t.Fatal("revocation not persisted", got, err)
	}
	if err = s.SaveWorkspaceSession(grant); err != nil {
		t.Fatal(err)
	}
	if got, err = s.WorkspaceSession(grant.TokenHash); err != nil || got.Revoked || got.Generation != grant.Generation+1 {
		t.Fatal("reauthorization reused the old grant generation", got, err)
	}
	if err = s.DeleteWorkspace(w.ID); err != nil {
		t.Fatal(err)
	}
	got, err = s.WorkspaceSession(grant.TokenHash)
	if err != nil || got.TokenHash != "" {
		t.Fatal("deleted workspace kept grant", got, err)
	}
}
