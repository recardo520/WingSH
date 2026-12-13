package sftptransfer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsDirectoryCommitWithoutHardLinks(t *testing.T) {
	dir := t.TempDir()
	parent, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	for _, target := range []string{"a", "配置文件.txt"} {
		if err = os.WriteFile(filepath.Join(dir, "upload.tmp"), []byte("first"), 0600); err != nil {
			t.Fatal(err)
		}
		if existed, err := rootAtomicNoClobberRename(parent, "upload.tmp", target); err != nil || existed {
			t.Fatal("commit", existed, err)
		}
		if err = os.WriteFile(filepath.Join(dir, "upload.tmp"), []byte("replacement"), 0600); err != nil {
			t.Fatal(err)
		}
		if existed, err := rootAtomicNoClobberRename(parent, "upload.tmp", target); err != nil || !existed {
			t.Fatal("collision", existed, err)
		}
		for name, want := range map[string]string{target: "first", "upload.tmp": "replacement"} {
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || string(data) != want {
				t.Fatalf("%s changed on collision: %q, %v", name, data, err)
			}
		}
	}
	for _, name := range []string{"../escape", `C:escape`, "NUL", "a/b"} {
		if _, err := rootAtomicNoClobberRename(parent, "upload.tmp", name); err == nil {
			t.Fatalf("accepted unsafe target %q", name)
		}
	}
}

func TestWindowsDirectoryCommitPinsRenamedParent(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "downloads")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	parent, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	if err = os.WriteFile(filepath.Join(dir, "upload.tmp"), []byte("download"), 0600); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(base, "moved")
	if err = os.Rename(dir, moved); err != nil {
		t.Skipf("filesystem prevents moving an open directory: %v", err)
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if existed, err := rootAtomicNoClobberRename(parent, "upload.tmp", "result"); err != nil || existed {
		t.Fatal(existed, err)
	}
	if _, err = os.Stat(filepath.Join(dir, "result")); !os.IsNotExist(err) {
		t.Fatal("commit escaped the pinned directory", err)
	}
	data, err := os.ReadFile(filepath.Join(moved, "result"))
	if err != nil || string(data) != "download" {
		t.Fatal("commit lost the original directory", err)
	}
}
