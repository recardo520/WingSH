package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"wingsh/internal/protocol"
	"wingsh/internal/update"
)

func TestSignRelease(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(t.TempDir())
	if _, err := privateKey("in-project", true); err == nil {
		t.Fatal("created a key in project")
	}
	path := filepath.Join(dir, "seed")
	key, err := privateKey(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = privateKey(path, true); !os.IsExist(err) {
		t.Fatal("key overwrite", err)
	}
	if err = os.WriteFile("notes", []byte("release notes"), 0600); err != nil {
		t.Fatal(err)
	}
	names := update.Names(protocol.AppVersion, runtime.GOOS, runtime.GOARCH)
	if len(names) == 0 {
		t.Skip("unsupported host")
	}
	if err = os.MkdirAll(output, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(output, names[0])
	if err = os.WriteFile(file, []byte("test package"), 0600); err != nil {
		t.Fatal(err)
	}
	const repo = "test/WingSH"
	if err = run(path, false, repo, "notes", "", false, []string{file}); err != nil {
		t.Fatal(err)
	}
	client, err := update.New(repo, base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)), "0.0.0", output)
	if err != nil {
		t.Fatal(err)
	}
	m, err := client.Check(t.Context(), true)
	if err != nil || m.Notes != "release notes" || len(m.Assets) != 1 {
		t.Fatal(m, err)
	}
	if _, err = client.VerifiedPath(m.Assets[0]); err != nil {
		t.Fatal(err)
	}
}
