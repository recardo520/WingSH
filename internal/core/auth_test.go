package core

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func TestRememberAuthenticationSecretFailureAndForget(t *testing.T) {
	for _, method := range []string{"password", "private_key"} {
		t.Run(method, func(t *testing.T) {
			c := securityCore(t)
			settings := &protocol.SSHSettings{AuthMethod: method}
			if method == "private_key" {
				settings.PrivateKeyPath = "/fixture/id_ed25519"
			}
			h, err := c.SaveHost(HostInput{Name: "remember", Address: "localhost", User: "tester", Policy: "confirm", SSH: settings})
			if err != nil {
				t.Fatal(err)
			}
			unavailable := errors.New("credential service unavailable")
			c.hostState.writeSecret = func(string, string) error { return unavailable }
			if err = c.StoreAuthenticationSecret(h.ID, "fixture-secret", true); !errors.Is(err, unavailable) || !strings.Contains(err.Error(), "无法记住凭据") {
				t.Fatal("save failure lost its cause or actionable message", err)
			}
			c.mu.Lock()
			view := c.credentialViewLocked(c.hostState.hosts[h.ID])
			_, cached := c.hostState.passwords[h.ID]
			c.mu.Unlock()
			if view.CredentialStatus != "none" || cached {
				t.Fatal("failed save reported remembered or silently cached the secret", view.CredentialStatus)
			}
			// A user can explicitly continue for this run without a working service.
			if err = c.StoreAuthenticationSecret(h.ID, "fixture-secret", false); err != nil {
				t.Fatal(err)
			}
			c.mu.Lock()
			view = c.credentialViewLocked(c.hostState.hosts[h.ID])
			c.mu.Unlock()
			if view.CredentialStatus != "session" {
				t.Fatal("temporary secret was not labelled session-only", view.CredentialStatus)
			}
			stored := ""
			c.hostState.writeSecret = func(_ string, secret string) error { stored = secret; return nil }
			c.hostState.readSecret = func(string) (string, error) {
				if stored == "" {
					return "", store.ErrCredentialNotFound
				}
				return stored, nil
			}
			c.hostState.deleteSecret = func(string) error { stored = ""; return nil }
			for _, secret := range []string{"fixture-secret", "updated-fixture-secret"} {
				if err = c.StoreAuthenticationSecret(h.ID, secret, true); err != nil {
					t.Fatal(err)
				}
				c.mu.Lock()
				view = c.credentialViewLocked(c.hostState.hosts[h.ID])
				matches := c.hostState.passwords[h.ID] == secret && c.hostState.secretSaved[h.ID]
				c.mu.Unlock()
				if stored != secret || !matches || view.CredentialStatus != "saved" {
					t.Fatal("remember/update did not publish the saved credential")
				}
			}
			if err = c.ForgetAuthenticationSecret(h.ID); err != nil {
				t.Fatal(err)
			}
			c.mu.Lock()
			view = c.credentialViewLocked(c.hostState.hosts[h.ID])
			_, cached = c.hostState.passwords[h.ID]
			_, saved := c.hostState.secretSaved[h.ID]
			c.mu.Unlock()
			if stored != "" || cached || saved || view.CredentialStatus != "none" {
				t.Fatal("forget retained credentials or a remembered status")
			}
		})
	}
}

func TestTemporaryAndPrivateKeyCredentialsAfterCoreRestart(t *testing.T) {
	for _, test := range []struct {
		method   string
		remember bool
	}{{"password", false}, {"private_key", false}, {"private_key", true}} {
		name := test.method + "/temporary"
		if test.remember {
			name = test.method + "/remembered"
		}
		t.Run(name, func(t *testing.T) {
			c := securityCore(t)
			settings := &protocol.SSHSettings{AuthMethod: test.method}
			if test.method == "private_key" {
				settings.PrivateKeyPath = "/fixture/id_ed25519"
			}
			h, err := c.SaveHost(HostInput{Name: "restart", Address: "localhost", User: "tester", Policy: "confirm", SSH: settings})
			if err != nil {
				t.Fatal(err)
			}
			stored := ""
			c.hostState.writeSecret = func(_ string, secret string) error { stored = secret; return nil }
			if err = c.StoreAuthenticationSecret(h.ID, "restart-fixture-secret", test.remember); err != nil {
				t.Fatal(err)
			}
			if err = c.Close(); err != nil {
				t.Fatal(err)
			}
			next, err := New(c.db, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			reads := 0
			next.hostState.readSecret = func(string) (string, error) {
				reads++
				if stored == "" {
					return "", store.ErrCredentialNotFound
				}
				return stored, nil
			}
			unlock := next.lockHostPath(h.ID)
			failures := next.loadConnectionCredentials(h.ID)
			unlock()
			if len(failures) != 0 {
				t.Fatal(failures)
			}
			next.mu.Lock()
			view := next.credentialViewLocked(next.hostState.hosts[h.ID])
			secret, cached := next.hostState.passwords[h.ID]
			next.mu.Unlock()
			if test.remember {
				if !cached || secret != stored || reads != 1 || view.CredentialStatus != "saved" || view.CredentialKind != "passphrase" {
					t.Fatal("remembered private-key passphrase did not load automatically")
				}
			} else if cached || reads != 0 || stored != "" || view.CredentialStatus != "none" {
				t.Fatal("temporary credential survived the core restart")
			}
		})
	}
}

func TestKnownHostImportMatchesFrozenTargetAndRevocation(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, entry, fingerprint string
		allowed                  bool
	}{
		{"hashed", knownhosts.Line([]string{knownhosts.HashHostname("node.example.test")}, key), ssh.FingerprintSHA256(key), true},
		{"wildcard", knownhosts.Line([]string{"*.example.test"}, key), ssh.FingerprintSHA256(key), true},
		{"different host", knownhosts.Line([]string{"other.example.test"}, key), ssh.FingerprintSHA256(key), false},
		{"wrong selection", knownhosts.Line([]string{"node.example.test"}, key), "SHA256:wrong", false},
		{"revoked", "@revoked " + knownhosts.Line([]string{"node.example.test"}, key), ssh.FingerprintSHA256(key), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := securityCore(t)
			h, err := c.SaveHost(HostInput{Name: "fixture", Address: "node.example.test", User: "tester", Policy: "confirm"})
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(t.TempDir(), "known_hosts")
			original := []byte(test.entry + "\n")
			if err := os.WriteFile(file, original, 0600); err != nil {
				t.Fatal(err)
			}
			imported, err := c.ImportKnownHost(h.ID, file, test.fingerprint)
			if (err == nil) != test.allowed {
				t.Fatalf("allowed=%v result=%+v error=%v", test.allowed, imported, err)
			}
			if test.allowed && (imported.Fingerprint != test.fingerprint || imported.TrustedKey == "") {
				t.Fatalf("missing selected trust: %+v", imported)
			}
			data, err := os.ReadFile(file)
			if err != nil || !bytes.Equal(data, original) {
				t.Fatalf("source file was modified: %v", err)
			}
			if test.allowed {
				c.mu.Lock()
				c.connectionState.connections["busy"] = &liveConnection{view: protocol.Connection{HostID: h.ID, State: "awaiting_user_action"}, cancel: func() {}}
				c.mu.Unlock()
				if _, err := c.ImportKnownHost(h.ID, file, test.fingerprint); err == nil || asError(err).Code != "RESOURCE_BUSY" {
					t.Fatalf("changed trust during connection: %v", err)
				}
			}
		})
	}
}

func TestJumpPasswordIsRequiredBeforeDial(t *testing.T) {
	c := securityCore(t)
	jump, err := c.SaveHost(HostInput{Name: "jump", Address: "127.0.0.1", Port: 9, User: "tester", Policy: "deny"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := c.SaveHost(HostInput{Name: "target", Address: "target.test", User: "tester", Policy: "auto", Password: "target secret", SSH: &protocol.SSHSettings{JumpHostID: jump.ID}})
	if err != nil {
		t.Fatal(err)
	}
	opened, err := c.Open(h.ID, true)
	if err != nil || opened.State != "awaiting_user_action" || opened.Error == nil || opened.Error.Code != "AUTH_USER_ACTION_REQUIRED" || opened.Error.Details["host_id"] != jump.ID || opened.Error.Details["reason"] != "missing" || !strings.Contains(opened.Error.Message, "跳板主机") {
		t.Fatalf("missing jump password did not stop before dial: %+v %v", opened, err)
	}
}

func TestWrongPrivateKeyPassphraseClearsOnlyFailingHop(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(private, "fixture", []byte("correct"))
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	for _, viaJump := range []bool{false, true} {
		t.Run(map[bool]string{false: "target", true: "jump"}[viaJump], func(t *testing.T) {
			peer, _, _ := stalledSessionServer(t)
			c := securityCore(t)
			bad, err := c.SaveHost(HostInput{Name: "bad passphrase", Address: peer.Address, Port: peer.Port, User: peer.User, Policy: "auto", Password: "wrong", SSH: &protocol.SSHSettings{AuthMethod: "private_key", PrivateKeyPath: keyFile}})
			if err != nil {
				t.Fatal(err)
			}
			target := bad
			if viaJump {
				target, err = c.SaveHost(HostInput{Name: "target", Address: "target.test", User: "tester", Policy: "auto", Password: "target secret", SSH: &protocol.SSHSettings{JumpHostID: bad.ID}})
				if err != nil {
					t.Fatal(err)
				}
			}
			opened, err := c.Open(target.ID, true)
			if err != nil {
				t.Fatal(err)
			}
			got := awaitConnection(t, c, opened.ID, "awaiting_user_action")
			if got.Error == nil || got.Error.Code != "AUTH_USER_ACTION_REQUIRED" || got.Error.Details["host_id"] != bad.ID {
				t.Fatalf("wrong hop prompt: %+v", got)
			}
			c.mu.Lock()
			_, badCached := c.hostState.passwords[bad.ID]
			targetSecret := c.hostState.passwords[target.ID]
			c.mu.Unlock()
			if badCached || viaJump && targetSecret != "target secret" {
				t.Fatalf("credential clearing affected wrong hop: bad_cached=%v", badCached)
			}
		})
	}
}

func TestMissingPrivateKeyPassphraseIdentifiesFailingHop(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(private, "fixture", []byte("correct"))
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	for _, viaJump := range []bool{false, true} {
		t.Run(map[bool]string{false: "target", true: "jump"}[viaJump], func(t *testing.T) {
			peer, _, _ := stalledSessionServer(t)
			c := securityCore(t)
			authHost, err := c.SaveHost(HostInput{Name: "encrypted key", Address: peer.Address, Port: peer.Port, User: peer.User, Policy: "auto", SSH: &protocol.SSHSettings{AuthMethod: "private_key", PrivateKeyPath: keyFile}})
			if err != nil {
				t.Fatal(err)
			}
			target := authHost
			if viaJump {
				target, err = c.SaveHost(HostInput{Name: "target", Address: "target.test", User: "tester", Policy: "auto", Password: "target secret", SSH: &protocol.SSHSettings{JumpHostID: authHost.ID}})
				if err != nil {
					t.Fatal(err)
				}
			}
			opened, err := c.Open(target.ID, true)
			if err != nil {
				t.Fatal(err)
			}
			got := awaitConnection(t, c, opened.ID, "awaiting_user_action")
			if got.Error == nil || got.Error.Code != "AUTH_USER_ACTION_REQUIRED" || got.Error.Details["host_id"] != authHost.ID || got.Error.Details["reason"] != "missing" {
				t.Fatalf("missing passphrase identified the wrong hop: %+v", got)
			}
			if viaJump && !strings.Contains(got.Error.Message, "跳板主机") {
				t.Fatalf("missing jump context: %s", got.Error.Message)
			}
			// Use the returned authentication identity just as the desktop does.
			promptHostID := got.Error.Details["host_id"].(string)
			if err := c.StoreAuthenticationSecret(promptHostID, "correct", false); err != nil {
				t.Fatal(err)
			}
			c.mu.Lock()
			authSecret, targetSecret := c.hostState.passwords[authHost.ID], c.hostState.passwords[target.ID]
			c.mu.Unlock()
			if authSecret != "correct" || viaJump && targetSecret != "target secret" {
				t.Fatal("saving the missing passphrase changed the wrong host's credential")
			}
		})
	}
}

func TestPendingTargetJobProtectsJumpConfigurationAndTrust(t *testing.T) {
	c := securityCore(t)
	jump, err := c.SaveHost(HostInput{Name: "jump", Address: "jump.test", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := c.SaveHost(HostInput{Name: "target", Address: "target.test", User: "tester", Policy: "confirm", SSH: &protocol.SSHSettings{JumpHostID: jump.ID}})
	if err != nil {
		t.Fatal(err)
	}
	job := protocol.Job{ID: "job_pending_jump", HostID: target.ID, State: "pending_approval", IdempotencyKey: "pending-jump", SubmissionDigest: "digest", CreatedAt: time.Now().UTC()}
	if _, _, err := c.db.InsertJobExecution(job, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.jobState.tasks[job.ID] = &task{job: job, host: target, cancel: make(chan struct{}, 1)}
	c.mu.Unlock()
	if _, err := c.SaveHost(HostInput{ID: jump.ID, Name: jump.Name, Address: "changed.test", User: jump.User, Policy: jump.Policy}); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatalf("changed pending job's jump target: %v", err)
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(file, []byte(knownhosts.Line([]string{jump.Address}, key)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ImportKnownHost(jump.ID, file, ssh.FingerprintSHA256(key)); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatalf("changed pending job's jump trust: %v", err)
	}
	if _, err := c.SaveHost(HostInput{ID: jump.ID, Name: jump.Name, Address: jump.Address, User: jump.User, Policy: "deny"}); err != nil {
		t.Fatalf("pending dependency prevented policy tightening: %v", err)
	}
}

func TestLocalCredentialStorageIsIsolatedAndPersistsAcrossRestart(t *testing.T) {
	a, b := securityCore(t), securityCore(t)
	ha, err := a.SaveHost(HostInput{Name: "alpha", Address: "192.0.2.1", User: "ops", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	hb, err := b.SaveHost(HostInput{Name: "beta", Address: "192.0.2.2", User: "ops", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.StoreAuthenticationSecret(ha.ID, "alpha-secret", true); err != nil {
		t.Fatal(err)
	}
	if err = b.StoreAuthenticationSecret(hb.ID, "beta-secret", true); err != nil {
		t.Fatal(err)
	}
	if got, err := a.db.HostSecret(hb.ID); !errors.Is(err, store.ErrCredentialNotFound) || got != "" {
		t.Fatalf("data directory leaked credential: got=%q err=%v", got, err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(a.db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	unlock := reopened.lockHostPath(ha.ID)
	failures := reopened.loadConnectionCredentials(ha.ID)
	unlock()
	if len(failures) != 0 {
		t.Fatal(failures)
	}
	reopened.mu.Lock()
	got := reopened.hostState.passwords[ha.ID]
	reopened.mu.Unlock()
	if got != "alpha-secret" {
		t.Fatalf("persisted local secret mismatch: got=%q", got)
	}
}

func TestPrivateKeyStoredInLocalDatabaseSurvivesSourceDeletionAndPaste(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "fixture", []byte("key-pass"))
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(block)

	// 1. Public key content must be rejected immediately.
	c := securityCore(t)
	if _, err := c.InspectPrivateKeyContent(string(ssh.MarshalAuthorizedKey(sshPub))); err == nil || !strings.Contains(err.Error(), "公钥") {
		t.Fatalf("public key was not rejected: %v", err)
	}

	// 2. Import from file -> stored encrypted in SQLite -> delete source file -> edit name -> still connects / decrypts.
	keyFile := filepath.Join(t.TempDir(), "server.pem")
	if err := os.WriteFile(keyFile, pemBytes, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := c.InspectPrivateKeyFile(keyFile)
	if err != nil || !info.Encrypted || info.Name != "server.pem" {
		t.Fatalf("InspectPrivateKeyFile=%+v err=%v", info, err)
	}
	h, err := c.SaveHost(HostInput{
		Name:    "imported-key",
		Address: "192.0.2.30",
		User:    "ops",
		Policy:  "confirm",
		SSH:     &protocol.SSHSettings{AuthMethod: "private_key", PrivateKeyPath: keyFile},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !h.PrivateKeyStored || h.PrivateKeyName != "server.pem" {
		t.Fatalf("imported private key not marked stored: %+v", h)
	}
	// Remove original file on disk; editing host metadata must preserve saved key.
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	renamed, err := c.SaveHost(HostInput{
		ID:      h.ID,
		Name:    "imported-key-renamed",
		Address: h.Address,
		Port:    h.Port,
		User:    h.User,
		Policy:  "auto",
		SSH:     &h.SSHSettings,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !renamed.PrivateKeyStored || renamed.PrivateKeyName != "server.pem" {
		t.Fatalf("rename dropped stored private key: %+v", renamed)
	}
	keys, failures := c.loadConnectionPrivateKeys(h.ID)
	if len(failures) != 0 || !bytes.Equal(keys[h.ID], pemBytes) {
		t.Fatalf("stored private key unavailable after source deletion: failures=%v len=%d", failures, len(keys[h.ID]))
	}
	clearByteMap(keys)

	// 3. Direct pasted private key without any file path + restart persistence + ForgetAuthenticationPrivateKey.
	pasted, err := c.SaveHost(HostInput{
		Name:       "pasted-key",
		Address:    "192.0.2.31",
		User:       "ops",
		Policy:     "confirm",
		SSH:        &protocol.SSHSettings{AuthMethod: "private_key"},
		PrivateKey: string(pemBytes),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !pasted.PrivateKeyStored || pasted.PrivateKeyPath != "" || pasted.PrivateKeyName != "已粘贴私钥" {
		t.Fatalf("pasted private key metadata unexpected: %+v", pasted)
	}
	if err := c.StoreAuthenticationSecret(pasted.ID, "key-pass", true); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := New(c.db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.mu.Lock()
	reloaded := next.hostState.hosts[pasted.ID]
	next.mu.Unlock()
	if !reloaded.PrivateKeyStored {
		t.Fatalf("PrivateKeyStored lost across restart: %+v", reloaded)
	}
	keys, failures = next.loadConnectionPrivateKeys(pasted.ID)
	if len(failures) != 0 || !bytes.Equal(keys[pasted.ID], pemBytes) {
		t.Fatalf("reloaded pasted private key mismatch: failures=%v", failures)
	}
	clearByteMap(keys)
	if err := next.ForgetAuthenticationPrivateKey(pasted.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := next.db.HostPrivateKey(pasted.ID); !errors.Is(err, store.ErrCredentialNotFound) {
		t.Fatalf("ForgetAuthenticationPrivateKey did not delete key: %v", err)
	}

	// 4. Switching auth_method away from private_key clears stored private key.
	switched, err := next.SaveHost(HostInput{
		ID:      h.ID,
		Name:    renamed.Name,
		Address: renamed.Address,
		Port:    renamed.Port,
		User:    renamed.User,
		Policy:  renamed.Policy,
		SSH:     &protocol.SSHSettings{AuthMethod: "password"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if switched.PrivateKeyStored || switched.PrivateKeyPath != "" {
		t.Fatalf("switching auth method retained private key metadata: %+v", switched)
	}
	if _, err := next.db.HostPrivateKey(h.ID); !errors.Is(err, store.ErrCredentialNotFound) {
		t.Fatalf("switching auth method did not delete stored private key: %v", err)
	}
}

func TestSamePathPrivateKeyReplacementUsesNewDraftAndCommitsAtomically(t *testing.T) {
	c := securityCore(t)
	newKey := func() []byte {
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		block, err := ssh.MarshalPrivateKey(private, "fixture")
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(block)
	}
	oldKey, replacement := newKey(), newKey()
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, oldKey, 0600); err != nil {
		t.Fatal(err)
	}
	h, err := c.SaveHost(HostInput{Name: "key rotation", Address: "127.0.0.1", Port: 1, User: "tester", Policy: "confirm", SSH: &protocol.SSHSettings{AuthMethod: "private_key", PrivateKeyPath: path}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.StoreAuthenticationSecret(h.ID, "old-passphrase", true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, replacement, 0600); err != nil {
		t.Fatal(err)
	}
	in := HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: h.Policy, SSH: &h.SSHSettings, ReplacePrivateKey: true}
	probe, err := c.TestHostConnection(in)
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	usedNewKey := bytes.Equal(c.connectionState.connectionTests[probe.ID].privateKeys[h.ID], replacement)
	_, reusedOldPassphrase := c.connectionState.connectionTests[probe.ID].secrets[h.ID]
	c.mu.Unlock()
	if !usedNewKey || reusedOldPassphrase {
		t.Fatal("draft used the stored old key or old passphrase")
	}
	if err := c.CancelHostConnectionTest(probe.ID); err != nil {
		t.Fatal(err)
	}
	if stored, err := c.db.HostPrivateKey(h.ID); err != nil || !bytes.Equal(stored, oldKey) {
		t.Fatal("draft changed saved key", err)
	}
	missing := []string{"missing-workspace"}
	in.WorkspaceIDs = &missing
	if _, err := c.SaveHost(in); err == nil {
		t.Fatal("invalid workspace accepted")
	}
	if stored, err := c.db.HostPrivateKey(h.ID); err != nil || !bytes.Equal(stored, oldKey) {
		t.Fatal("failed replacement lost original key", err)
	}
	if secret, err := c.db.HostSecret(h.ID); err != nil || secret != "old-passphrase" {
		t.Fatal("failed replacement lost original passphrase", err)
	}
	in.WorkspaceIDs = nil
	if _, err := c.SaveHost(in); err != nil {
		t.Fatal(err)
	}
	if stored, err := c.db.HostPrivateKey(h.ID); err != nil || !bytes.Equal(stored, replacement) {
		t.Fatal("same-path replacement ignored", err)
	}
	if _, err := c.db.HostSecret(h.ID); !errors.Is(err, store.ErrCredentialNotFound) {
		t.Fatal("key rotation retained old passphrase", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveHost(in); err == nil {
		t.Fatal("missing replacement file silently accepted")
	}
	in.ReplacePrivateKey = false
	if _, err := c.SaveHost(in); err != nil {
		t.Fatal("metadata edit requires removed source file", err)
	}
	if stored, err := c.db.HostPrivateKey(h.ID); err != nil || !bytes.Equal(stored, replacement) {
		t.Fatal("metadata edit lost imported key", err)
	}
}

func TestCredentialMetadataFailurePreservesPreviousSecretAndMemory(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "credential rollback", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.StoreAuthenticationSecret(h.ID, "previous-secret", true); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER reject_host_edits BEFORE UPDATE ON hosts BEGIN SELECT RAISE(ABORT,'fixture host metadata failure'); END`); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []func() error{
		func() error { return c.StoreAuthenticationSecret(h.ID, "replacement-secret", true) },
		func() error { return c.ForgetAuthenticationSecret(h.ID) },
	} {
		if err := operation(); err == nil {
			t.Fatal("metadata failure hidden")
		}
		if secret, err := c.db.HostSecret(h.ID); err != nil || secret != "previous-secret" {
			t.Fatal("failed update changed saved credential", err)
		}
		c.mu.Lock()
		unchanged := c.hostState.passwords[h.ID] == "previous-secret" && c.hostState.secretSaved[h.ID] && c.hostState.hosts[h.ID].CredentialStatus == "saved"
		c.mu.Unlock()
		if !unchanged {
			t.Fatal("failed update changed in-memory credential")
		}
	}
}
