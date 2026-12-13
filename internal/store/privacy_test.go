package store

import (
	"bytes"

	"strings"
	"testing"

	"wingsh/internal/privacyconfig"
	"wingsh/internal/protocol"
)

func TestAppPrivacyEncryptedRevisionAndDelete(t *testing.T) {
	s := testStore(t)
	for _, id := range []string{"host_a", "host_b"} {
		if err := s.SaveHost(protocol.Host{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.AppPrivacy()
	if err != nil || c.Enabled() || c.Scope != "all" || !c.Secrets || c.Network || c.PII || c.ModelScore != .8 || c.AliasTTLHours != privacyconfig.DefaultAliasTTLHours {
		t.Fatal("defaults", c, err)
	}
	initialRevision := c.Revision
	c.Mode, c.Scope = "rules", "selected"
	c.AliasTTLHours = 24
	c.HostIDs = []string{"host_b", "host_a", "host_a"}
	c.CustomTerms = []string{"fixture-private-term", "fixture-private-term"}
	c, err = s.SaveAppPrivacy(c)
	if err != nil || c.Revision != initialRevision+1 || c.AliasTTLHours != 24 || len(c.CustomTerms) != 1 || strings.Join(c.HostIDs, ",") != "host_a,host_b" {
		t.Fatal(c, err)
	}
	badTTL := c
	badTTL.AliasTTLHours = 200
	if _, err = s.SaveAppPrivacy(badTTL); err == nil {
		t.Fatal("out-of-range alias TTL accepted")
	}
	if err = s.SaveHost(protocol.Host{ID: "host_a", Policy: "deny"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.AppPrivacy()
	if err != nil || got.CustomTerms[0] != "fixture-private-term" || got.Revision != c.Revision {
		t.Fatal("host save changed privacy", got, err)
	}
	var sealed []byte
	if err = s.read.QueryRow("SELECT terms_cipher FROM app_privacy WHERE id=1").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("fixture-private-term")) {
		t.Fatal("plaintext terms")
	}
	if _, err = s.cipher.Open(nil, nil, sealed, []byte("privacy:host_a")); err == nil {
		t.Fatal("AAD from an incorrect scope was accepted")
	}
	deleted, err := s.DeleteHost(protocol.Host{ID: "host_a"})
	if err != nil || deleted.Revision != c.Revision+1 || strings.Join(deleted.HostIDs, ",") != "host_b" {
		t.Fatal("selected IDs not pruned", deleted, err)
	}
	c.HostIDs = []string{"host_a"}
	if _, err = s.SaveAppPrivacy(c); err == nil {
		t.Fatal("missing host accepted")
	}
	got, err = s.AppPrivacy()
	if err != nil || got.Revision != deleted.Revision {
		t.Fatal("failed save changed revision", got, err)
	}
	got.Scope = "all"
	got, err = s.SaveAppPrivacy(got)
	if err != nil || len(got.HostIDs) != 0 {
		t.Fatal("scope retained IDs", got, err)
	}
}
