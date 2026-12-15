package core

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/credential"
	"wingsh/internal/hostbundle"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func bundleDestination(t *testing.T) *Core {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	aead, err := credential.Cipher(key)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir(), aead)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(db, nil, nil)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); db.Close() })
	return c
}

func writeBundle(t *testing.T, sealed []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hosts.wingsh")
	if err := os.WriteFile(path, sealed, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHostBundleMigratesEveryAuthenticationAndJump(t *testing.T) {
	source, target := securityCore(t), bundleDestination(t)
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(private, "bundle fixture", []byte("fixture-key-password"))
	if err != nil {
		t.Fatal(err)
	}
	key := pem.EncodeToMemory(block)
	keyPath := filepath.Join(t.TempDir(), "private-key")
	if err = os.WriteFile(keyPath, key, 0600); err != nil {
		t.Fatal(err)
	}
	save := func(name, auth, jump, path, content string) protocol.Host {
		t.Helper()
		h, err := source.SaveHost(HostInput{Name: name, Address: name + ".example.test", Port: 2222, User: "tester", Policy: "confirm", Production: true, SSH: &protocol.SSHSettings{AuthMethod: auth, JumpHostID: jump, PrivateKeyPath: path, AgentSocket: "/source/agent.sock", AgentFingerprint: "SHA256:fixture-agent", ChannelBudget: 8}, PrivateKey: content})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	jump := save("jump", "password", "", "", "")
	if err = source.StoreAuthenticationSecret(jump.ID, "fixture-jump-password", true); err != nil {
		t.Fatal(err)
	}
	file := save("file-key", "private_key", "", keyPath, "")
	if err = os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if err = source.StoreAuthenticationSecret(file.ID, "fixture-key-password", true); err != nil {
		t.Fatal(err)
	}
	pasted := save("pasted-key", "private_key", "", "", string(key))
	agent := save("agent", "agent", "", "", "")
	mfa := save("mfa", "keyboard_interactive", "", "", "")
	password := save("session-password", "password", jump.ID, "", "")
	if err = source.StoreAuthenticationSecret(password.ID, "fixture-session-password", false); err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(private.Public())
	if err != nil {
		t.Fatal(err)
	}
	jump.TrustedKey = base64.StdEncoding.EncodeToString(pub.Marshal())
	jump.Fingerprint = ssh.FingerprintSHA256(pub)
	if err = source.db.SaveHost(jump); err != nil {
		t.Fatal(err)
	}
	source.mu.Lock()
	source.hostState.hosts[jump.ID] = jump
	source.mu.Unlock()
	ids := []string{password.ID, file.ID, pasted.ID, agent.ID, mfa.ID}
	sealed, exported, err := source.ExportHostBundle(ids, "fixture-bundle-password")
	if err != nil || exported.Count != 6 {
		t.Fatalf("export: %+v %v", exported, err)
	}
	if len(exported.Warnings) < 3 || bytes.Contains(sealed, []byte("fixture-session-password")) || bytes.Contains(sealed, []byte("PRIVATE KEY")) {
		t.Fatal("missing portability warnings or plaintext credentials in export")
	}
	path := writeBundle(t, sealed)
	preview, err := target.PreviewHostBundle(path, "fixture-bundle-password")
	if err != nil || len(preview.Hosts) != 6 {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	encodedPreview, err := json.Marshal(preview)
	if err != nil || bytes.Contains(encodedPreview, []byte("fixture-session-password")) || bytes.Contains(encodedPreview, []byte("PRIVATE KEY")) {
		t.Fatal("preview leaked credential")
	}
	prior, err := target.SaveHost(HostInput{Name: "jump", Address: "unchanged.example.test", User: "tester", Policy: "deny"})
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := target.SaveWorkspace(WorkspaceInput{Name: "destination-project"})
	if err != nil {
		t.Fatal(err)
	}
	imported, err := target.ImportHostBundle(path, "fixture-bundle-password", preview.Digest, ids, workspace.ID)
	if err != nil || imported.Count != 6 {
		t.Fatalf("import: %+v %v", imported, err)
	}
	hosts, err := target.db.Hosts()
	if err != nil || len(hosts) != 7 {
		t.Fatalf("hosts: %d %v", len(hosts), err)
	}
	byName := map[string]protocol.Host{}
	for _, host := range hosts {
		if host.ID == prior.ID {
			if host.Address != prior.Address || host.Policy != prior.Policy {
				t.Fatal("existing host overwritten")
			}
			continue
		}
		byName[host.Name] = host
		if source.hostState.hosts[host.ID].ID != "" || host.Port != 2222 || host.ChannelBudget != 8 || host.Policy != "confirm" || !host.Production {
			t.Fatal("identity or settings were not migrated correctly")
		}
	}
	if byName["session-password"].JumpHostID != byName["jump"].ID || byName["agent"].AgentFingerprint != "SHA256:fixture-agent" || byName["mfa"].AuthMethod != "keyboard_interactive" {
		t.Fatal("jump or authentication settings lost")
	}
	if byName["jump"].TrustedKey != jump.TrustedKey || byName["jump"].Fingerprint != jump.Fingerprint {
		t.Fatal("pinned host identity lost")
	}
	for name, expected := range map[string]string{"jump": "fixture-jump-password", "session-password": "fixture-session-password", "file-key": "fixture-key-password"} {
		secret, err := target.db.HostSecret(byName[name].ID)
		if err != nil || secret != expected {
			t.Fatalf("credential not reencrypted for %s: %v", name, err)
		}
	}
	for _, name := range []string{"file-key", "pasted-key"} {
		host := byName[name]
		stored, err := target.db.HostPrivateKey(host.ID)
		if err != nil || !bytes.Equal(stored, key) || host.PrivateKeyPath != "" || !host.PrivateKeyStored {
			t.Fatalf("private key migration failed for %s: %v", name, err)
		}
	}
	w, err := target.db.Workspace(workspace.ID)
	if err != nil || len(w.HostIDs) != 6 {
		t.Fatal("imported project membership incomplete", err)
	}
	if len(target.connectionState.connections) != 0 || len(target.jobState.tasks) != 0 || len(target.hostState.approvalGrants) != 0 {
		t.Fatal("import created live resources or transferred approvals")
	}
	// A repeated user import creates new IDs, never mutates the existing batch.
	second, err := target.ImportHostBundle(path, "fixture-bundle-password", preview.Digest, []string{file.ID}, "")
	if err != nil || second.Count != 1 {
		t.Fatal("single selected host import failed", err)
	}
}

func TestHostBundleValidationAndNoWritesOnFailure(t *testing.T) {
	c := securityCore(t)
	host := protocol.Host{ID: "export-id", Name: "fixture", Address: "192.0.2.1", Port: 22, User: "tester", Policy: "deny", SSHSettings: protocol.SSHSettings{AuthMethod: "password"}}
	encode := func(doc bundleDocument) string {
		t.Helper()
		plain, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := hostbundle.Seal(plain, "fixture-password")
		if err != nil {
			t.Fatal(err)
		}
		return writeBundle(t, sealed)
	}
	path := encode(bundleDocument{Version: 1, Hosts: []bundledHost{{Host: host}}})
	preview, err := c.PreviewHostBundle(path, "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, password, digest, workspace string
		ids                               []string
	}{
		{"wrong password", "wrong-password", preview.Digest, "", []string{host.ID}},
		{"stale digest", "fixture-password", "old-digest", "", []string{host.ID}},
		{"missing project", "fixture-password", preview.Digest, "missing", []string{host.ID}},
		{"unknown selection", "fixture-password", preview.Digest, "", []string{"missing"}},
		{"duplicate selection", "fixture-password", preview.Digest, "", []string{host.ID, host.ID}},
		{"empty selection", "fixture-password", preview.Digest, "", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := c.ImportHostBundle(path, test.password, test.digest, test.ids, test.workspace); err == nil {
				t.Fatal("invalid import succeeded")
			}
			rows, err := c.db.Hosts()
			if err != nil || len(rows) != 0 || len(c.hostState.hosts) != 0 {
				t.Fatal("failed import left partial hosts", err)
			}
		})
	}
	for name, change := range map[string]func(*bundleDocument){
		"future version": func(d *bundleDocument) { d.Version = 2 },
		"duplicate host": func(d *bundleDocument) { d.Hosts = append(d.Hosts, d.Hosts[0]) },
		"missing jump":   func(d *bundleDocument) { d.Hosts[0].Host.JumpHostID = "missing" },
		"self jump":      func(d *bundleDocument) { d.Hosts[0].Host.JumpHostID = host.ID },
		"invalid policy": func(d *bundleDocument) { d.Hosts[0].Host.Policy = "anything" },
		"invalid auth":   func(d *bundleDocument) { d.Hosts[0].Host.AuthMethod = "anything" },
		"too many hosts": func(d *bundleDocument) { d.Hosts = make([]bundledHost, hostbundle.MaxHosts+1) },
		"oversized secret": func(d *bundleDocument) {
			d.Hosts[0].Secret = strings.Repeat("x", 1025)
		},
		"secret with NUL": func(d *bundleDocument) { d.Hosts[0].Secret = "secret\x00suffix" },
		"agent socket with NUL": func(d *bundleDocument) {
			d.Hosts[0].Host.AuthMethod = "agent"
			d.Hosts[0].Host.AgentSocket = "/tmp/agent\x00.sock"
		},
		"invalid private key": func(d *bundleDocument) {
			d.Hosts[0].Host.AuthMethod = "private_key"
			d.Hosts[0].PrivateKey = []byte("invalid")
		},
		"missing pinned identity": func(d *bundleDocument) { d.Hosts[0].Host.Fingerprint = "SHA256:invalid" },
	} {
		t.Run(name, func(t *testing.T) {
			doc := bundleDocument{Version: 1, Hosts: []bundledHost{{Host: host}}}
			change(&doc)
			if _, err := c.PreviewHostBundle(encode(doc), "fixture-password"); err == nil {
				t.Fatal("malformed document was accepted")
			}
		})
	}
	if _, _, err := c.ExportHostBundle(nil, "fixture-password"); err == nil {
		t.Fatal("empty export succeeded")
	}
	if _, _, err := c.ExportHostBundle([]string{"missing"}, "fixture-password"); err == nil {
		t.Fatal("unknown host export succeeded")
	}
	// A foreign private-key path is never read during import.
	foreign := host
	foreign.AuthMethod, foreign.PrivateKeyPath = "private_key", filepath.Join(t.TempDir(), "does-not-exist")
	foreignPath := encode(bundleDocument{Version: 1, Hosts: []bundledHost{{Host: foreign}}})
	foreignPreview, err := c.PreviewHostBundle(foreignPath, "fixture-password")
	if err != nil || len(foreignPreview.Hosts[0].Warnings) == 0 {
		t.Fatal("missing private key must be explicit", err)
	}
	if _, err = c.ImportHostBundle(foreignPath, "fixture-password", foreignPreview.Digest, []string{host.ID}, ""); err != nil {
		t.Fatal(err)
	}
	rows, _ := c.db.Hosts()
	if len(rows) != 1 || rows[0].PrivateKeyPath != "" || rows[0].PrivateKeyStored {
		t.Fatal("foreign path or fabricated private key survived import")
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 100)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PreviewHostBundle(path, "fixture-password"); err == nil {
		t.Fatal("corrupted file was accepted")
	}
}

func TestHostBundleDecodeBounds(t *testing.T) {
	hosts := strings.TrimSuffix(strings.Repeat("{},", hostbundle.MaxHosts), ",")
	doc, err := decodeHostBundle(strings.NewReader(`{"version":1,"hosts":[` + hosts + `]}`))
	if err != nil || len(doc.Hosts) != hostbundle.MaxHosts || cap(doc.Hosts) > hostbundle.MaxHosts {
		t.Fatal("incorrect host limit", err)
	}
	doc.clear()

	// The next entry must be rejected before decoding it. The unread tail
	// proves rejection happens during streaming, not after expanding the array.
	reader := strings.NewReader(`{"version":1,"hosts":[` + hosts + `,{"secret":"` + strings.Repeat("x", 64<<10) + `"}]}`)
	doc, err = decodeHostBundle(reader)
	if err == nil || doc.Hosts != nil || reader.Len() < 32<<10 {
		t.Fatal("decoded an over-limit host array")
	}

	for _, data := range []string{
		`null`,
		`{"version":1}`,
		`{"version":1,"hosts":null}`,
		`{"version":1,"version":1,"hosts":[]}`,
		`{"version":1,"hosts":[],"hosts":[]}`,
		`{"version":1,"hosts":[],"unknown":1}`,
		`{"version":1,"hosts":[{"private_key":"c2VjcmV0","unknown":1}]}`,
		`{"version":1,"hosts":[`,
		`{"version":1,"hosts":[]} {}`,
	} {
		doc, err := decodeHostBundle(strings.NewReader(data))
		if err == nil || doc.Hosts != nil {
			t.Fatal("accepted malformed document or returned partial credentials")
		}
	}
}

func TestHostBundleRejectsFIFO(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("requires POSIX FIFOs")
	}
	mkfifo, err := exec.LookPath("mkfifo")
	if err != nil {
		t.Skip("mkfifo is unavailable")
	}
	fifo := filepath.Join(t.TempDir(), "hosts.wingsh")
	if output, err := exec.Command(mkfifo, fifo).CombinedOutput(); err != nil {
		t.Fatalf("create FIFO: %v: %s", err, output)
	}
	link := filepath.Join(t.TempDir(), "link.wingsh")
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fifo, link} {
		t.Run(filepath.Base(filepath.Dir(path)), func(t *testing.T) {
			done := make(chan error, 1)
			go func() {
				_, _, err := readHostBundle(path, "fixture-password")
				done <- err
			}()
			select {
			case err := <-done:
				if err == nil || err.Error() != "Host bundle must be a regular file of at most 32 MiB" {
					t.Fatal("FIFO was not rejected as a non-regular file", err)
				}
			case <-time.After(2 * time.Second):
				// Unblock a regressed reader so the test does not leave a
				// goroutine waiting on a FIFO after reporting the failure.
				if writer, err := os.OpenFile(fifo, os.O_RDWR, 0); err == nil {
					writer.Close()
				}
				t.Fatal("opening a FIFO blocked waiting for a writer")
			}
		})
	}
}

func TestHostBundleImportsNormalizedPrivateKey(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "bundle normalization fixture")
	if err != nil {
		t.Fatal(err)
	}
	key := pem.EncodeToMemory(block)
	defer clear(key)
	foreignKey := bytes.ReplaceAll(key, []byte("\n"), []byte("\r"))
	defer clear(foreignKey)
	doc := bundleDocument{Version: 1, Hosts: []bundledHost{{
		Host:       protocol.Host{ID: "foreign-key", Name: "fixture", Address: "192.0.2.1", Port: 22, User: "tester", Policy: "deny", SSHSettings: protocol.SSHSettings{AuthMethod: "private_key"}},
		PrivateKey: foreignKey,
	}}}
	plain, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	sealed, err := hostbundle.Seal(plain, "fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	path := writeBundle(t, sealed)
	c := bundleDestination(t)
	preview, err := c.PreviewHostBundle(path, "fixture-password")
	if err != nil {
		t.Fatal("preview rejected a normalizable private key", err)
	}
	if _, err := c.ImportHostBundle(path, "fixture-password", preview.Digest, []string{"foreign-key"}, ""); err != nil {
		t.Fatal(err)
	}
	hosts, err := c.db.Hosts()
	if err != nil || len(hosts) != 1 || !hosts[0].PrivateKeyStored {
		t.Fatal("normalized key host was not imported", err)
	}
	stored, err := c.db.HostPrivateKey(hosts[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(stored)
	if !bytes.Equal(stored, key) {
		t.Fatal("stored original private key instead of normalized contents")
	}
	if _, err := ssh.ParsePrivateKey(stored); err != nil {
		t.Fatal("imported private key cannot be used for authentication", err)
	}
}
