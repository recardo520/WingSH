//go:build !windows

package desktop

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"wingsh/internal/buildinfo"
	skillassets "wingsh/skills"
)

func TestInstallCLIValidatesVersionAndReplacesSymlink(t *testing.T) {
	dir := t.TempDir()
	expected := buildinfo.Info{AppVersion: "test", ProtocolVersion: "1", BuildID: "fixture"}
	version, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "bundled-cli")
	content := []byte("#!/bin/sh\nprintf '%s\n' '" + string(version) + "'\n")
	if err = os.WriteFile(source, content, 0755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "old-cli")
	if err = os.WriteFile(old, []byte("preserve original"), 0700); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "wingsh")
	if err = os.Symlink(old, dest); err != nil {
		t.Fatal(err)
	}
	wrong := expected
	wrong.BuildID = "other"
	if _, err = installCLI(source, dest, wrong); err == nil {
		t.Fatal("mismatched CLI installed")
	}
	if info, err := os.Lstat(dest); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("failed install replaced destination", err)
	}
	result, err := installCLI(source, dest, expected)
	if err != nil || result.Path != dest {
		t.Fatal(result, err)
	}
	if b, err := os.ReadFile(old); err != nil || string(b) != "preserve original" {
		t.Fatal("symlink source changed", err)
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != string(content) {
		t.Fatal("CLI copy differs", err)
	}
	if info, err := os.Stat(dest); err != nil || info.Mode().Perm()&0111 == 0 {
		t.Fatal("CLI is not executable", err)
	}
	if actual, err := readCLIVersion(dest); err != nil || actual != expected {
		t.Fatal(actual, err)
	}
	if _, err := installCLI(filepath.Join(dir, "missing"), dest, expected); err == nil {
		t.Fatal("missing bundle accepted")
	}
}

func TestSyncInstalledCLIUpdatesExistingInstallation(t *testing.T) {
	expected := buildinfo.Info{AppVersion: "test", ProtocolVersion: "1", BuildID: "current"}
	for _, oldBuild := range []string{"previous", ""} {
		t.Run("old-build-"+oldBuild, func(t *testing.T) {
			dir := t.TempDir()
			source, dest := filepath.Join(dir, "bundled"), filepath.Join(dir, "wingsh")
			writeCLI := func(path string, info buildinfo.Info) {
				t.Helper()
				data, err := json.Marshal(info)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' '"+string(data)+"'\n"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			writeCLI(source, expected)
			old := expected
			old.BuildID = oldBuild
			writeCLI(dest, old)
			if err := syncInstalledCLI(source, dest, expected); err != nil {
				t.Fatal(err)
			}
			if got, err := readCLIVersion(dest); err != nil || got != expected {
				t.Fatal("installed CLI was not updated", got, err)
			}
			before, err := os.Stat(dest)
			if err != nil {
				t.Fatal(err)
			}
			if err := syncInstalledCLI(filepath.Join(dir, "missing-source"), dest, expected); err != nil {
				t.Fatal("current CLI should not require a copy", err)
			}
			after, err := os.Stat(dest)
			if err != nil || !os.SameFile(before, after) {
				t.Fatal("current CLI was rewritten", err)
			}
		})
	}
}

func TestSyncInstalledCLIPreservesFilesOnFailure(t *testing.T) {
	expected := buildinfo.Info{AppVersion: "test", ProtocolVersion: "1", BuildID: "current"}
	old := expected
	old.BuildID = "previous"
	oldJSON, _ := json.Marshal(old)
	for _, scenario := range []string{"missing destination", "invalid destination", "incomplete version", "symlink", "missing bundle", "mismatched bundle", "development"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			source, dest := filepath.Join(dir, "bundled"), filepath.Join(dir, "wingsh")
			content := []byte("#!/bin/sh\nprintf '%s\\n' '" + string(oldJSON) + "'\n")
			wantError := true
			version := expected
			switch scenario {
			case "missing destination":
				wantError = false
			case "invalid destination":
				content = []byte("user-owned file")
			case "incomplete version":
				content = []byte("#!/bin/sh\nprintf '{}\\n'\n")
			case "development":
				version.BuildID, wantError = "development", false
			}
			if scenario != "missing destination" {
				if err := os.WriteFile(dest, content, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "symlink" {
				target := filepath.Join(dir, "custom-cli")
				if err := os.Rename(dest, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, dest); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "mismatched bundle" {
				if err := os.WriteFile(source, content, 0755); err != nil {
					t.Fatal(err)
				}
			}
			err := syncInstalledCLI(source, dest, version)
			if (err != nil) != wantError {
				t.Fatalf("unexpected update error: %v", err)
			}
			got, err := os.ReadFile(dest)
			if scenario == "missing destination" {
				if !os.IsNotExist(err) {
					t.Fatal("startup installed CLI without an existing installation", err)
				}
			} else if err != nil || !bytes.Equal(got, content) {
				t.Fatal("update modified the existing file on failure", err)
			}
			if scenario == "symlink" {
				if st, err := os.Lstat(dest); err != nil || st.Mode()&os.ModeSymlink == 0 {
					t.Fatal("startup replaced a custom symlink", err)
				}
			}
		})
	}
}

func TestInstallSkillBackupIdempotencyAndSymlinkBoundary(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wingsh")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(file, []byte("old instructions"), 0644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "custom.txt")
	if err := os.WriteFile(other, []byte("preserve"), 0644); err != nil {
		t.Fatal(err)
	}
	content := []byte("new instructions")
	result, err := installSkill(dir, content, skillHash([]byte("old instructions")))
	if err != nil || result.Backup == "" {
		t.Fatal(result, err)
	}
	if b, err := os.ReadFile(result.Backup); err != nil || string(b) != "old instructions" {
		t.Fatal("backup missing", err)
	}
	if b, err := os.ReadFile(other); err != nil || string(b) != "preserve" {
		t.Fatal("unrelated file changed", err)
	}
	entries, _ := os.ReadDir(dir)
	again, err := installSkill(dir, content, "")
	if err != nil || again.Backup != "" {
		t.Fatal("idempotent update backed up", again, err)
	}
	after, _ := os.ReadDir(dir)
	if len(entries) != len(after) {
		t.Fatal("idempotent update created files")
	}
	link := filepath.Join(t.TempDir(), "wingsh")
	if err = os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err = installSkill(link, []byte("different"), skillHash(content)); err == nil {
		t.Fatal("modified symlink source")
	}
	if _, err = installSkill(link, content, ""); err != nil {
		t.Fatal("same-content symlink rejected", err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != string(content) {
		t.Fatal("linked source changed", err)
	}
	if err = os.WriteFile(file, make([]byte, (1<<20)+1), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = installSkill(dir, content, ""); err == nil {
		t.Fatal("unbounded old Skill accepted")
	}
	if _, err = (&Service{}).InstallSkill("unknown"); err == nil {
		t.Fatal("unknown target accepted")
	}
}

func TestBuiltCLIInstallation(t *testing.T) {
	source := os.Getenv("WINGSH_BUILT_CLI")
	if source == "" {
		t.Skip("set WINGSH_BUILT_CLI to the isolated production CLI")
	}
	expected, err := readCLIVersion(source)
	if err != nil {
		t.Fatal(err)
	}
	if expected.BuildID == "" {
		t.Fatal("production CLI has no injected build ID")
	}
	dest := filepath.Join(t.TempDir(), "wingsh")
	if _, err := installCLI(source, dest, expected); err != nil {
		t.Fatal(err)
	}
	actual, err := readCLIVersion(dest)
	if err != nil || actual != expected {
		t.Fatalf("installed CLI version mismatch: %+v %v", actual, err)
	}
}

func TestEmbeddedSkillInstallation(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "skills", "wingsh", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(source, skillassets.WingSH) {
		t.Fatal("embedded skill differs from source")
	}
	result, err := installSkill(filepath.Join(t.TempDir(), "wingsh"), skillassets.WingSH, "")
	if err != nil {
		t.Fatal(err)
	}
	installed, err := os.ReadFile(result.Path)
	if err != nil || !bytes.Equal(installed, source) {
		t.Fatal("installed skill differs from embedded source", err)
	}
}

func TestSkillDiagnosticsTracksInstallationVersionAndErrors(t *testing.T) {
	isolatedSkillHome(t)
	codex := t.TempDir()
	claude := t.TempDir()
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	if got := diagnoseSkills(); got["codex"].Current || got["claude"].Current || got["codex"].Error != "" {
		t.Fatalf("missing skills should need setup: %+v", got)
	}
	dir, err := skillInstallDirectory("codex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := installSkill(dir, skillassets.WingSH, ""); err != nil {
		t.Fatal(err)
	}
	if got := diagnoseSkills(); !got["codex"].Current || got["claude"].Current {
		t.Fatalf("tool readiness is not isolated: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("outdated instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := diagnoseSkills(); got["codex"].Current {
		t.Fatal("outdated skill reported current")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "relative-path")
	if got := diagnoseSkills(); got["claude"].Error == "" || got["claude"].Current {
		t.Fatalf("invalid configuration was hidden: %+v", got)
	}
}
