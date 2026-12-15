package store

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func TestImportHostsRollsBackOnSecondDuplicateID(t *testing.T) {
	for _, secondID := range []string{"existing", "imported"} {
		t.Run(secondID, func(t *testing.T) {
			s := testStore(t)
			existing := protocol.Host{ID: "existing", Name: "original", TrustedKey: "original-trust"}
			originalKey := []byte("original-private-key")
			if err := s.SaveHostWithCredentials(existing, nil, nil, &HostCredentialMutation{
				Secret: ptrSecret("original-secret"), PrivateKey: &HostPrivateKeyMutation{Set: originalKey},
			}); err != nil {
				t.Fatal(err)
			}
			workspace := protocol.Workspace{ID: "workspace", Name: "Workspace", HostIDs: []string{existing.ID}}
			if err := s.SaveWorkspace(workspace); err != nil {
				t.Fatal(err)
			}
			hosts := []protocol.Host{{ID: "imported", Name: "new"}, {ID: secondID, Name: "replacement"}}
			mutations := map[string]HostCredentialMutation{
				"imported": {Secret: ptrSecret("imported-secret"), PrivateKey: &HostPrivateKeyMutation{Set: []byte("imported-key")}},
				"existing": {Secret: ptrSecret("replacement-secret"), PrivateKey: &HostPrivateKeyMutation{Set: []byte("replacement-key")}},
			}
			if err := s.ImportHosts(hosts, mutations, workspace.ID); err == nil {
				t.Fatal("import accepted a duplicate ID in the second host")
			}
			assertHostBundleRowCounts(t, s, 1, 1, 1)
			if _, err := s.Host("imported"); !IsNotFound(err) {
				t.Fatalf("first host was not rolled back: %v", err)
			}
			if _, err := s.HostSecret("imported"); !errors.Is(err, ErrCredentialNotFound) {
				t.Fatalf("first host secret was not rolled back: %v", err)
			}
			if _, err := s.HostPrivateKey("imported"); !errors.Is(err, ErrCredentialNotFound) {
				t.Fatalf("first host private key was not rolled back: %v", err)
			}
			if got, err := s.Host(existing.ID); err != nil || !reflect.DeepEqual(got, existing) {
				t.Fatalf("existing host changed: got %+v, err=%v", got, err)
			}
			if got, err := s.HostSecret(existing.ID); err != nil || got != "original-secret" {
				t.Fatalf("existing secret changed: %v", err)
			}
			if got, err := s.HostPrivateKey(existing.ID); err != nil || !bytes.Equal(got, originalKey) {
				t.Fatalf("existing private key changed: %v", err)
			}
			if got, err := s.Workspace(workspace.ID); err != nil || !reflect.DeepEqual(got, workspace) {
				t.Fatalf("workspace changed: got %+v, err=%v", got, err)
			}
		})
	}
}

func TestImportHostsPersistsBatchWithLocalCipher(t *testing.T) {
	for _, workspaceID := range []string{"workspace", ""} {
		name := "with workspace"
		if workspaceID == "" {
			name = "without workspace"
		}
		t.Run(name, func(t *testing.T) {
			s := testStore(t)
			if workspaceID != "" {
				if err := s.SaveWorkspace(protocol.Workspace{ID: workspaceID, Name: "Workspace"}); err != nil {
					t.Fatal(err)
				}
			}
			hosts := []protocol.Host{
				{ID: "import_a", Name: "Alpha", Address: "192.0.2.10", Port: 22, User: "ops", Policy: "confirm", TrustedKey: "trusted-a"},
				{ID: "import_b", Name: "Beta", Address: "192.0.2.11", Port: 2222, User: "admin", Policy: "deny", TrustedKey: "trusted-b"},
				{ID: "import_c", Name: "No saved credentials", Address: "192.0.2.12", Port: 22, User: "ops"},
			}
			mutations := map[string]HostCredentialMutation{
				"import_a": {Secret: ptrSecret("alpha-import-secret"), PrivateKey: &HostPrivateKeyMutation{Set: []byte("alpha-import-private-key")}},
				"import_b": {Secret: ptrSecret("beta-import-secret"), PrivateKey: &HostPrivateKeyMutation{Set: []byte("beta-import-private-key")}},
			}
			if err := s.ImportHosts(hosts, mutations, workspaceID); err != nil {
				t.Fatal(err)
			}
			memberships := 0
			if workspaceID != "" {
				memberships = len(hosts)
				got, err := s.Workspace(workspaceID)
				if err != nil || !reflect.DeepEqual(got.HostIDs, []string{"import_a", "import_b", "import_c"}) {
					t.Fatalf("imported membership: got %+v, err=%v", got, err)
				}
			}
			assertHostBundleRowCounts(t, s, len(hosts), len(mutations), memberships)
			otherCipher, err := credential.Cipher(bytes.Repeat([]byte{8}, 32))
			if err != nil {
				t.Fatal(err)
			}
			for _, host := range hosts {
				if got, err := s.Host(host.ID); err != nil || !reflect.DeepEqual(got, host) {
					t.Fatalf("host %s: got %+v, err=%v", host.ID, got, err)
				}
				mutation, ok := mutations[host.ID]
				if !ok {
					if _, err := s.HostSecret(host.ID); !errors.Is(err, ErrCredentialNotFound) {
						t.Fatalf("unexpected secret for %s: %v", host.ID, err)
					}
					if _, err := s.HostPrivateKey(host.ID); !errors.Is(err, ErrCredentialNotFound) {
						t.Fatalf("unexpected private key for %s: %v", host.ID, err)
					}
					continue
				}
				if got, err := s.HostSecret(host.ID); err != nil || got != *mutation.Secret {
					t.Fatalf("secret did not round trip for %s: %v", host.ID, err)
				}
				if got, err := s.HostPrivateKey(host.ID); err != nil || !bytes.Equal(got, mutation.PrivateKey.Set) {
					t.Fatalf("private key did not round trip for %s: %v", host.ID, err)
				}
				var secretCipher, keyCipher []byte
				if err := s.read.QueryRow("SELECT secret_cipher, private_key_cipher FROM host_credentials WHERE host_id=?", host.ID).Scan(&secretCipher, &keyCipher); err != nil {
					t.Fatal(err)
				}
				for _, field := range []struct {
					name   string
					sealed []byte
					plain  []byte
					aad    []byte
				}{
					{"secret", secretCipher, []byte(*mutation.Secret), hostSecretAAD(host.ID)},
					{"private key", keyCipher, mutation.PrivateKey.Set, hostPrivateKeyAAD(host.ID)},
				} {
					if bytes.Contains(field.sealed, field.plain) {
						t.Fatalf("%s for %s was stored in plaintext", field.name, host.ID)
					}
					if got, err := s.cipher.Open(nil, nil, field.sealed, field.aad); err != nil || !bytes.Equal(got, field.plain) {
						t.Fatalf("%s for %s was not encrypted with the local key: %v", field.name, host.ID, err)
					}
					if _, err := otherCipher.Open(nil, nil, field.sealed, field.aad); err == nil {
						t.Fatalf("%s for %s decrypted with a foreign key", field.name, host.ID)
					}
				}
			}
		})
	}
}

func TestImportHostsMissingWorkspaceDoesNotWrite(t *testing.T) {
	s := testStore(t)
	hosts := []protocol.Host{{ID: "import_a"}, {ID: "import_b"}}
	mutations := map[string]HostCredentialMutation{
		"import_a": {Secret: ptrSecret("import-secret"), PrivateKey: &HostPrivateKeyMutation{Set: []byte("import-private-key")}},
		"import_b": {Secret: ptrSecret("second-secret")},
	}
	if err := s.ImportHosts(hosts, mutations, "missing-workspace"); err == nil {
		t.Fatal("import accepted a nonexistent workspace")
	}
	assertHostBundleRowCounts(t, s, 0, 0, 0)
	if _, err := s.Workspace("missing-workspace"); err == nil {
		t.Fatal("import created the nonexistent workspace")
	}
}

func assertHostBundleRowCounts(t *testing.T, s *Store, hosts, credentials, memberships int) {
	t.Helper()
	var gotHosts, gotCredentials, gotMemberships int
	err := s.read.QueryRow(`SELECT
		(SELECT COUNT(*) FROM hosts),
		(SELECT COUNT(*) FROM host_credentials),
		(SELECT COUNT(*) FROM workspace_hosts)`).Scan(&gotHosts, &gotCredentials, &gotMemberships)
	if err != nil {
		t.Fatal(err)
	}
	if gotHosts != hosts || gotCredentials != credentials || gotMemberships != memberships {
		t.Fatalf("row counts: hosts=%d credentials=%d memberships=%d; want %d, %d, %d", gotHosts, gotCredentials, gotMemberships, hosts, credentials, memberships)
	}
}
