package store

import (
	"bytes"

	"testing"

	"wingsh/internal/privacyconfig"
	"wingsh/internal/protocol"
)

func TestPrivacyExceptionsEncryptedScopedAndPrunedOnHostDeletion(t *testing.T) {
	s := testStore(t)
	for _, id := range []string{"a", "b"} {
		if err := s.SaveHost(protocol.Host{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	cfg := DefaultPrivacy()
	cfg.Mode = "rules"
	cfg.Scope = "selected"
	cfg.HostIDs = []string{"a"}
	cfg.ModelScore = .9
	cfg.AllowTerms = []privacyconfig.AllowTerm{{Value: "synthetic-private.internal", Category: "network", HostID: "b"}}
	got, err := s.SaveAppPrivacy(cfg)
	if err != nil || len(got.HostIDs) != 1 || got.HostIDs[0] != "a" {
		t.Fatal("exception expanded protection scope", got, err)
	}
	var sealed []byte
	if err = s.read.QueryRow(`SELECT allow_cipher FROM app_privacy`).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte(cfg.AllowTerms[0].Value)) {
		t.Fatal("exception not encrypted", err)
	}
	if _, err = s.cipher.Open(nil, nil, sealed, appPrivacyAAD); err == nil {
		t.Fatal("exception used terms AAD")
	}
	read, err := s.AppPrivacy()
	if err != nil || len(read.AllowTerms) != 1 || read.AllowTerms[0] != cfg.AllowTerms[0] || read.ModelScore != .9 {
		t.Fatal(read, err)
	}
	cfg.AllowTerms[0].HostID = "missing"
	if _, err = s.SaveAppPrivacy(cfg); err == nil {
		t.Fatal("missing scoped host accepted")
	}
	deleted, err := s.DeleteHost(protocol.Host{ID: "b"})
	if err != nil || len(deleted.AllowTerms) != 0 || deleted.Revision != got.Revision+1 || len(deleted.HostIDs) != 1 {
		t.Fatal("host-scoped exception retained", deleted, err)
	}
}
