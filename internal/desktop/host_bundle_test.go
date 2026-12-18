package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wingsh/internal/hostbundle"
)

func TestSaveHostBundleWritesEncryptedBytes(t *testing.T) {
	plain := []byte(`{"hosts":[{"name":"private-host","password":"private-password"}]}`)
	sealed, err := hostbundle.Seal(plain, "bundle-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, replace := range []bool{false, true} {
		name := "new file"
		if replace {
			name = "replace existing file"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "hosts.wingsh")
			var original os.FileInfo
			if replace {
				if err := os.WriteFile(path, bytes.Repeat([]byte("old-export"), 1024), 0644); err != nil {
					t.Fatal(err)
				}
				var err error
				original, err = os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			input := bytes.Clone(sealed)
			if err := saveEncryptedBundle(path, input); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(input, sealed) {
				t.Fatal("save modified the encrypted input")
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, sealed) {
				t.Fatalf("saved file differs from encrypted input: %v", err)
			}
			if bytes.Contains(got, []byte("private-password")) || bytes.Contains(got, []byte("private-host")) {
				t.Fatal("saved file contains plaintext host data")
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() {
				t.Fatalf("export is not a regular file: %v", info.Mode())
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
				t.Fatalf("export permissions = %04o, want 0600", info.Mode().Perm())
			}
			if original != nil && os.SameFile(original, info) {
				t.Fatal("export overwrote the original file in place")
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
				t.Fatalf("unexpected files after save: %v, err=%v", entries, err)
			}
		})
	}
}

func TestSaveHostBundleFailurePreservesOriginal(t *testing.T) {
	for _, scenario := range []string{"missing parent", "file as parent", "directory destination"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			originalPath := filepath.Join(dir, "original.wingsh")
			path := filepath.Join(dir, "missing", "hosts.wingsh")
			switch scenario {
			case "file as parent":
				path = filepath.Join(originalPath, "hosts.wingsh")
			case "directory destination":
				path = filepath.Join(dir, "hosts.wingsh")
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				originalPath = filepath.Join(path, "original.wingsh")
			}
			original := []byte("original encrypted export")
			if err := os.WriteFile(originalPath, original, 0600); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(originalPath)
			if err != nil {
				t.Fatal(err)
			}
			if err := saveEncryptedBundle(path, []byte{0, 255, 128, 1, 0, 13, 10}); err == nil {
				t.Fatal("save succeeded with an invalid destination")
			}
			got, err := os.ReadFile(originalPath)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatalf("failed save changed the original export: %v", err)
			}
			after, err := os.Stat(originalPath)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Fatalf("failed save replaced the original or changed its permissions: %v", err)
			}
			if scenario != "directory destination" {
				if _, err := os.Stat(path); err == nil {
					t.Fatal("failed save created the destination")
				}
			}
			err = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if strings.HasPrefix(entry.Name(), ".wingsh-bundle-") {
					t.Errorf("failed save left a temporary file: %s", path)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSaveHostBundleDoesNotRewriteConfirmedPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	existing := path + ".wingsh"
	original := []byte("existing encrypted export")
	if err := os.WriteFile(existing, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveEncryptedBundle(path, []byte("new export")); err == nil {
		t.Fatal("missing extension was silently changed")
	}
	got, err := os.ReadFile(existing)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatalf("unconfirmed target changed: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected output files: %v, %v", entries, err)
	}
}
