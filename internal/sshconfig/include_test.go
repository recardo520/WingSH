package sshconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoundedIncludePreservesOrderAndIdentityDeduplication(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("config", "Include nodes-*\nHost *\n ProxyJump other\n User fallback\n IdentityFile ~/.ssh/key\n")
	write("nodes-a", "Host app\n HostName 192.0.2.1\n User selected\n ProxyCommand helper %h %p\n IdentityFile "+filepath.Join(dir, "key")+"\n IdentityFile ~/.ssh/key\n")
	b, err := Read(filepath.Join(dir, "config"), home)
	if err != nil {
		t.Fatal(err)
	}
	items, err := Parse(string(b), home, "default")
	if err != nil || len(items) != 1 || !items[0].Supported || items[0].User != "selected" || !items[0].HasProxy || items[0].Jump != "" {
		t.Fatal(items, err)
	}
	write("nodes-a", "Include config\n")
	if _, err = Read(filepath.Join(dir, "config"), home); err == nil || !strings.Contains(err.Error(), "cyclic") {
		t.Fatal("cycle accepted", err)
	}
	write("nodes-a", "Host ok\n")
	outside := filepath.Join(t.TempDir(), "secret")
	if err = os.WriteFile(outside, []byte("Host bad"), 0600); err != nil {
		t.Fatal(err)
	}
	write("config", "Include "+outside+"\n")
	if _, err = Read(filepath.Join(dir, "config"), home); err == nil {
		t.Fatal("read outside trusted roots")
	}
	if err = os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	write("config", "Include escape\n")
	if _, err = Read(filepath.Join(dir, "config"), home); err == nil {
		t.Fatal("include symlink escaped")
	}
	write("config", "Include ${HOME}/anything\n")
	if _, err = Read(filepath.Join(dir, "config"), home); err == nil {
		t.Fatal("expanded environment")
	}
}

func TestUnsupportedAuthenticationIsReportedPerHost(t *testing.T) {
	items, err := Parse("Host good\n HostName 192.0.2.1\nHost bad\n HostKeyAlias other\nHost agentless\n IdentityAgent none\n", t.TempDir(), "u")
	if err != nil || len(items) != 3 {
		t.Fatal(items, err)
	}
	for _, item := range items {
		if item.Alias == "bad" && item.Supported || item.Alias != "bad" && !item.Supported {
			t.Fatal(item)
		}
	}
	items, err = Parse("Host app\n HostName original\nMatch exec 'do-not-execute'\n HostName changed\nHost other\n HostName another\n", t.TempDir(), "u")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Supported {
			t.Fatal("Match semantics silently ignored", item)
		}
	}
}

func TestMacClientSettingsAreWarningsAndUnsafeSettingsStillBlock(t *testing.T) {
	text := "Host *\n UseKeychain yes\n AddKeysToAgent yes\n IdentitiesOnly yes\n ForwardAgent no\nHost app\n HostName 192.0.2.1\nHost unsafe\n ForwardAgent yes\n"
	items, err := Parse(text, t.TempDir(), "ops")
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	for _, item := range items {
		if item.Supported != (item.Alias == "app") || len(item.Warnings) < 4 {
			t.Fatal(item)
		}
	}
}

func TestTolerantIncludeSkipsOutsideFilesWithSourceWarning(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh")
	outside := filepath.Join(home, ".orbstack", "ssh")
	for _, folder := range []string{dir, outside} {
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "config"), []byte("Host untrusted\n ProxyCommand dangerous\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "config"), filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(dir, "config")
	text := "Include ~/.orbstack/ssh/config\nInclude escape\nHost usable\n HostName 192.0.2.1\n"
	if err := os.WriteFile(filename, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	data, warnings, err := ReadWithWarnings(filename, home)
	if err != nil || len(warnings) != 2 || !strings.Contains(warnings[0], filename+":1") || !strings.Contains(warnings[1], filename+":2") {
		t.Fatal(warnings, err)
	}
	if strings.Contains(string(data), "untrusted") || strings.Contains(string(data), "dangerous") {
		t.Fatal("outside content read")
	}
	items, err := Parse(string(data), home, "ops")
	if err != nil || len(items) != 1 || items[0].Alias != "usable" || !items[0].Supported {
		t.Fatal(items, err)
	}
	if _, err = Read(filename, home); err == nil {
		t.Fatal("strict include policy weakened")
	}
	if err = os.WriteFile(filename, []byte("Include config\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = ReadWithWarnings(filename, home); err == nil {
		t.Fatal("tolerant includes accepted cycle")
	}
}
