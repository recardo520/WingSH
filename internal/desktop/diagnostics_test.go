//go:build !windows

package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wingsh/internal/core"
	"wingsh/internal/credential"
	"wingsh/internal/store"
)

func TestDiagnosticsDistinguishesOldCLIAndBoundedFailures(t *testing.T) {
	aead, err := credential.Cipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir(), aead)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c, err := core.New(db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := New(c)
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	missing := s.diagnostics(nil)
	if missing.CLIError == "" || missing.Match || missing.DataDir != db.Directory() {
		t.Fatal(missing)
	}
	file := filepath.Join(dir, "wingsh")
	fallback := filepath.Join(t.TempDir(), "wingsh")
	if err = os.WriteFile(fallback, []byte("#!/bin/sh\nprintf '%s\\n' '{\"app_version\":\"0.1.0\",\"protocol_version\":\"1.0\",\"build_id\":\"fixture\"}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	found := s.diagnostics([]string{filepath.Join(dir, "missing"), fallback})
	if found.CLIError != "" || found.CLIPath != fallback || found.CLISource != "common_install" {
		t.Fatal("common installation not discovered", found)
	}
	if err = os.WriteFile(file, []byte("#!/bin/sh\nprintf '%s\\n' '{\"app_version\":\"0.1.0\",\"protocol_version\":\"1.0\"}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	old := s.diagnostics([]string{fallback})
	if old.CLIError != "" || old.Match || old.CLIPath != file || old.CLI.BuildID != "" || old.CLISource != "path" {
		t.Fatal(old)
	}
	if err = os.WriteFile(file, []byte("#!/bin/sh\nprintf invalid\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if invalid := s.diagnostics([]string{fallback}); invalid.CLIError == "" || invalid.Match || invalid.CLIPath != file {
		t.Fatal(invalid)
	}
	// The shell's executable wins over Finder's PATH, even when the latter
	// resolves to a broken or different binary.
	if actual := s.diagnosticsWithShell([]string{file}, fallback, nil); actual.CLIError != "" || actual.CLIPath != fallback || actual.CLISource != "shell" {
		t.Fatal("user shell discovery did not take precedence", actual)
	}
	s.mu.Lock()
	s.cliSyncError = "automatic CLI update failed"
	s.mu.Unlock()
	if failed := s.diagnosticsWithShell(nil, fallback, nil); !strings.Contains(failed.CLIError, "automatic CLI update failed") || failed.CLIPath != fallback {
		t.Fatal("startup update failure was hidden", failed)
	}
	if failed := s.diagnosticsWithShell(nil, file, nil); !strings.Contains(failed.CLIError, "automatic CLI update failed") || !strings.Contains(failed.CLIError, "CLI 未返回") {
		t.Fatal("version failure replaced the startup update failure", failed)
	}
	var b diagnosticBuffer
	if _, err = b.Write(bytes.Repeat([]byte{1}, 16<<10)); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Write([]byte{2}); err == nil {
		t.Fatal("unbounded version output accepted")
	}
}
