package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSSHImportPreviewSyncConflictsAndNoExecution(t *testing.T) {
	c := securityCore(t)
	file := filepath.Join(t.TempDir(), "config")
	write := func(s string) {
		t.Helper()
		if e := os.WriteFile(file, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("Host jump\n HostName 192.0.2.1\nHost app\n HostName 192.0.2.2\n ProxyJump jump\n")
	preview, e := c.SSHImportPreview(file)
	if e != nil {
		t.Fatal(e)
	}
	results, e := c.SSHImportApply(file, preview.Digest, []string{"app", "jump"})
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range results {
		if r.Error != "" {
			t.Fatal(r)
		}
	}
	appID, jumpID := results[0].HostID, results[1].HostID
	c.mu.Lock()
	app := c.hostState.hosts[appID]
	jump := c.hostState.hosts[jumpID]
	c.mu.Unlock()
	if app.JumpHostID != jumpID || app.TrustedKey != "" || app.Policy != "confirm" {
		t.Fatal(app)
	}
	write("Host jump\n HostName 192.0.2.1\nHost app\n HostName 192.0.2.9\n ProxyJump jump\n")
	if _, e = c.SSHImportApply(file, preview.Digest, []string{"app"}); e == nil {
		t.Fatal("file changed without review")
	}
	preview, e = c.SSHImportPreview(file)
	if e != nil {
		t.Fatal(e)
	}
	results, e = c.SSHImportApply(file, preview.Digest, []string{"app"})
	if e != nil || results[0].Error != "" || results[0].HostID != appID {
		t.Fatal(results, e)
	}
	if _, e = c.SaveHost(HostInput{ID: jumpID, Name: jump.Name, Address: "edited.example", User: jump.User, Port: jump.Port, Policy: jump.Policy}); e != nil {
		t.Fatal(e)
	}
	preview, e = c.SSHImportPreview(file)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range preview.Candidates {
		if v.Alias == "jump" && v.Conflict == "" {
			t.Fatal("local modifications not detected")
		}
	}
}

func TestSSHImportPreservesUsableHostsAndExposesSkippedIncludes(t *testing.T) {
	c := securityCore(t)
	file := filepath.Join(t.TempDir(), "config")
	outside := filepath.Join(t.TempDir(), "orbstack-config")
	if err := os.WriteFile(outside, []byte("Host skipped\n ProxyCommand must-not-run\n"), 0600); err != nil {
		t.Fatal(err)
	}
	text := "Include " + outside + "\nHost *\n UseKeychain yes\n AddKeysToAgent yes\n IdentitiesOnly yes\n ForwardAgent no\nHost app\n HostName 192.0.2.42\n"
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := c.SSHImportPreview(file)
	if err != nil || len(preview.Warnings) != 1 || len(preview.Candidates) != 1 || !preview.Candidates[0].Supported {
		t.Fatal(preview, err)
	}
	results, err := c.SSHImportApply(file, preview.Digest, []string{"app"})
	if err != nil || len(results) != 1 || results[0].Error != "" || results[0].HostID == "" {
		t.Fatal(results, err)
	}
}
