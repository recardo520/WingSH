//go:build !windows

package desktop

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
	"wingsh/internal/buildinfo"
)

func TestCLIInstallConfiguresRealShellAndIsIdempotent(t *testing.T) {
	for _, shellName := range []string{"zsh", "bash", "fish"} {
		t.Run(shellName, func(t *testing.T) {
			shell, err := exec.LookPath(shellName)
			if err != nil {
				t.Skipf("%s not installed", shellName)
			}
			home := filepath.Join(t.TempDir(), "user's tools $(unused)")
			if err := os.MkdirAll(home, 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			t.Setenv("SHELL", shell)
			t.Setenv("ZDOTDIR", "")
			if err := os.Unsetenv("ZDOTDIR"); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv("PATH", "/usr/bin:/bin")
			// A later startup file can reset PATH, including macOS path_helper.
			profile := ".zprofile"
			if shellName == "bash" {
				profile = ".bash_profile"
			}
			original := []byte("export PATH=/usr/bin:/bin\nexport KEEP_ME=preserved\n")
			if shellName != "fish" {
				if err := os.WriteFile(filepath.Join(home, profile), original, 0600); err != nil {
					t.Fatal(err)
				}
			}
			expected := buildinfo.Info{AppVersion: "test", ProtocolVersion: "1", BuildID: "fixture"}
			version, _ := json.Marshal(expected)
			source := filepath.Join(t.TempDir(), "bundled-cli")
			if err := os.WriteFile(source, []byte("#!/bin/sh\nprintf '%s\\n' '"+string(version)+"'\n"), 0755); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(home, ".local", "bin", "wingsh")
			installed, err := installCLIWithPath(source, dest, home, expected)
			if err != nil || !installed.PathConfigured || installed.PathError != "" {
				t.Fatalf("install: %+v %v", installed, err)
			}
			if shellName != "fish" {
				if len(installed.PathBackups) != 1 {
					t.Fatalf("expected existing profile backup: %+v", installed)
				}
				backup, err := os.ReadFile(installed.PathBackups[0])
				if err != nil || string(backup) != string(original) {
					t.Fatalf("backup does not preserve profile: %s %v", backup, err)
				}
				modified, _ := os.ReadFile(filepath.Join(home, profile))
				if !strings.HasPrefix(string(modified), string(original)) {
					t.Fatal("unrelated shell settings changed")
				}
			}
			found, err := lookupShellCLI()
			if err != nil || found != dest {
				t.Fatalf("new login/interactive shell resolves %q instead of %q: %v", found, dest, err)
			}
			if shellName == "zsh" {
				out, err := exec.Command(shell, "-c", "command -v wingsh").Output()
				if err != nil || strings.TrimSpace(string(out)) != dest {
					t.Fatalf("noninteractive AI shell cannot find CLI: %s %v", out, err)
				}
			}
			again, err := installCLIWithPath(source, dest, home, expected)
			if err != nil || !again.PathConfigured || len(again.PathBackups) != 0 {
				t.Fatalf("reinstall changed shell configuration: %+v %v", again, err)
			}
		})
	}
}

func TestCLIPathHonorsCustomZDotDir(t *testing.T) {
	shell, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not installed")
	}
	home := t.TempDir()
	configDir := filepath.Join(home, "dotfiles")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", shell)
	t.Setenv("ZDOTDIR", "")
	if err := os.Unsetenv("ZDOTDIR"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	if err := os.WriteFile(filepath.Join(home, ".zshenv"), []byte("export ZDOTDIR='"+configDir+"'\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "wingsh"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := configureCLIPath(home, dir); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{filepath.Join(home, ".zshenv"), filepath.Join(configDir, ".zprofile"), filepath.Join(configDir, ".zshrc")} {
		content, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(content), pathBlockStart) {
			t.Fatalf("missing PATH block in %s: %v", file, err)
		}
	}
	if found, err := lookupShellCLI(); err != nil || found != filepath.Join(dir, "wingsh") {
		t.Fatal(found, err)
	}
}

func TestShellPathConfigPreservesSymlinksAndRejectsUnsafeFiles(t *testing.T) {
	home := t.TempDir()
	_, block, err := shellPathConfig(home, filepath.Join(home, ".local", "bin"), "/bin/zsh", home, "")
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "managed-dotfile")
	file := filepath.Join(home, ".zshrc")
	original := "export MY_SETTING=preserved"
	if err := os.WriteFile(target, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
	backup, err := updateShellPathConfig(file, block)
	if err != nil || backup == "" {
		t.Fatal(backup, err)
	}
	if info, err := os.Lstat(file); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("dotfile symlink was replaced", err)
	}
	if content, _ := os.ReadFile(target); !strings.HasPrefix(string(content), original+"\n") {
		t.Fatal("original shell settings changed")
	}
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("dotfile permissions changed", err)
	}
	bad := filepath.Join(home, "bad-config")
	if err := os.WriteFile(bad, []byte(pathBlockStart+"\nunclosed"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := updateShellPathConfig(bad, block); err == nil {
		t.Fatal("incomplete managed block overwritten")
	}
	fifo := filepath.Join(home, "fifo")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := updateShellPathConfig(fifo, block); err == nil {
		t.Fatal("FIFO accepted as shell configuration")
	}
	if _, _, err := shellPathConfig(home, "/tmp/bad\npath", "/bin/zsh", home, ""); err == nil {
		t.Fatal("newline in PATH accepted")
	}
	// Never hide a partial install behind a generic success notice.
	t.Setenv("SHELL", "/unsupported/shell")
	if _, err := configureCLIPath(home, filepath.Join(home, ".local", "bin")); err == nil {
		t.Fatal("unsupported shell reported configured")
	}
}

func TestCLIInstallReportsPathFailureWithoutLosingInstalledBinary(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SHELL", "/unsupported/shell")
	expected := buildinfo.Info{AppVersion: "test", ProtocolVersion: "1", BuildID: "fixture"}
	version, _ := json.Marshal(expected)
	source, dest := filepath.Join(dir, "source"), filepath.Join(dir, "wingsh")
	if err := os.WriteFile(source, []byte("#!/bin/sh\nprintf '%s\\n' '"+string(version)+"'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	result, err := installCLIWithPath(source, dest, dir, expected)
	if err != nil || result.PathError == "" || result.PathConfigured || result.Path != dest {
		t.Fatalf("partial installation not reported: %+v %v", result, err)
	}
	if version, err := readCLIVersion(dest); err != nil || version != expected {
		t.Fatal("installed CLI lost after PATH failure", version, err)
	}
}

func TestCLIInstallDoesNotClaimReadyWhenStartupSkipsPathBlock(t *testing.T) {
	shell, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("SHELL", shell)
	t.Setenv("PATH", "/usr/bin:/bin")
	if err := os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("return 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	expected := buildinfo.Info{AppVersion: "test", ProtocolVersion: "1", BuildID: "fixture"}
	version, _ := json.Marshal(expected)
	source := filepath.Join(t.TempDir(), "bundled-cli")
	if err := os.WriteFile(source, []byte("#!/bin/sh\nprintf '%s\\n' '"+string(version)+"'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	result, err := installCLIWithPath(source, filepath.Join(home, ".local", "bin", "wingsh"), home, expected)
	if err != nil || result.PathConfigured || result.PathError == "" || len(result.PathBackups) != 1 {
		t.Fatalf("startup skipped PATH block but reported ready: %+v %v", result, err)
	}
}
