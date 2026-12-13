package credential

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestLocalKeyPersistsAndRejectsMissingKeyForExistingDatabase(t *testing.T) {
	dir := t.TempDir()
	first, err := LoadOrCreateLocalKey(dir)
	if err != nil || len(first) != 32 {
		t.Fatal("create key", err)
	}
	second, err := LoadOrCreateLocalKey(dir)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatal("key changed", err)
	}
	if err = os.WriteFile(filepath.Join(dir, "wingsh.db"), []byte("fixture database"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(dir, masterKeyFile)); err != nil {
		t.Fatal(err)
	}
	if _, err = LoadOrCreateLocalKey(dir); err == nil {
		t.Fatal("generated replacement key for encrypted database")
	}
	if _, err = os.Stat(filepath.Join(dir, masterKeyFile)); !os.IsNotExist(err) {
		t.Fatal("missing key was replaced", err)
	}
	if err = os.WriteFile(filepath.Join(dir, masterKeyFile), []byte(base64.StdEncoding.EncodeToString(first)), 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := LoadOrCreateLocalKey(dir)
	if err != nil || !bytes.Equal(first, restored) {
		t.Fatal("restored key failed", err)
	}
}

func TestLocalKeyRejectsMalformedMaterial(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, masterKeyFile), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateLocalKey(dir); err == nil {
		t.Fatal("accepted malformed key")
	}
}

func TestLocalKeyRejectsDirectoryAndSymlink(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, masterKeyFile)
	if err := os.Mkdir(keyPath, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateLocalKey(dir); err == nil {
		t.Fatal("accepted directory as key")
	}
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "external-key")
	content := []byte(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err := os.WriteFile(target, content, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, keyPath); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := LoadOrCreateLocalKey(dir); err == nil {
		t.Fatal("accepted symlink as key")
	}
	after, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(after, content) {
		t.Fatal("external key changed", err)
	}
}
