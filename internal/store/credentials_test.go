package store

import (
	"bytes"
	"errors"
	"testing"
	"time"
	"wingsh/internal/credential"

	"wingsh/internal/protocol"
)

func TestHostCredentialsEncryptedRoundTripIsolationAndCascade(t *testing.T) {
	s := testStore(t)
	h := protocol.Host{ID: "host_cred", Name: "cred", Address: "192.0.2.10", Port: 22, User: "ops", Policy: "confirm"}
	keyMaterial := []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nfixture-private-key-bytes\n-----END OPENSSH PRIVATE KEY-----\n")
	if err := s.SaveHostWithCredentials(h, nil, nil, &HostCredentialMutation{PrivateKey: &HostPrivateKeyMutation{Set: keyMaterial}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHostWithCredentials(h, nil, nil, &HostCredentialMutation{Secret: ptrSecret("super-secret-passphrase")}); err != nil {
		t.Fatal(err)
	}

	// Raw database ciphertext must not store plaintext secret or private key.
	var secretCipher, keyCipher []byte
	if err := s.read.QueryRow("SELECT secret_cipher, private_key_cipher FROM host_credentials WHERE host_id=?", h.ID).Scan(&secretCipher, &keyCipher); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(secretCipher, []byte("super-secret-passphrase")) || bytes.Contains(keyCipher, []byte("fixture-private-key-bytes")) {
		t.Fatal("credentials were stored in plaintext")
	}

	gotSecret, err := s.HostSecret(h.ID)
	if err != nil || gotSecret != "super-secret-passphrase" {
		t.Fatalf("gotSecret=%q err=%v", gotSecret, err)
	}
	gotKey, err := s.HostPrivateKey(h.ID)
	if err != nil || !bytes.Equal(gotKey, keyMaterial) {
		t.Fatalf("private key mismatch: err=%v", err)
	}
	ids, err := s.HostPrivateKeyIDs()
	if err != nil || !ids[h.ID] {
		t.Fatalf("HostPrivateKeyIDs=%v err=%v", ids, err)
	}

	// Deleting secret keeps private key intact.
	if err := s.SaveHostWithCredentials(h, nil, nil, &HostCredentialMutation{ClearSecret: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HostSecret(h.ID); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("expected ErrCredentialNotFound after delete secret, got %v", err)
	}
	if gotKey, err = s.HostPrivateKey(h.ID); err != nil || !bytes.Equal(gotKey, keyMaterial) {
		t.Fatalf("DeleteHostSecret clobbered private key: err=%v", err)
	}

	// Deleting host cascades deletion of host_credentials.
	if _, err := s.DeleteHost(h); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HostPrivateKey(h.ID); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("expected cascade delete of private key, got %v", err)
	}
	var remaining int
	if err := s.read.QueryRow("SELECT COUNT(*) FROM host_credentials WHERE host_id=?", h.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("remaining rows=%d err=%v", remaining, err)
	}
}

func TestValidateEncryptionKeyAgainstCurrentCiphertext(t *testing.T) {
	s := testStore(t)
	h := protocol.Host{ID: "key-validation-host"}
	secret := "fixture-local-secret"
	if err := s.SaveHostWithCredentials(h, nil, nil, &HostCredentialMutation{Secret: &secret, PrivateKey: &HostPrivateKeyMutation{Set: []byte("fixture-key")}}); err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "key-validation-job", HostID: h.ID, IdempotencyKey: "key-validation-idem", SubmissionDigest: "submission", ExecutionDigest: "execution", State: "pending_approval", CreatedAt: time.Now().UTC()}
	if _, _, err := s.InsertJobExecution(j, ExecutionRecord{Script: "echo fixture", Execution: protocol.Execution{Digest: j.ExecutionDigest}}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateEncryptionKey(s.Directory(), s.cipher); err != nil {
		t.Fatal("correct key rejected", err)
	}
	wrong, err := credential.Cipher(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateEncryptionKey(s.Directory(), wrong); err == nil {
		t.Fatal("wrong key accepted")
	}
}

func ptrSecret(value string) *string { return &value }
