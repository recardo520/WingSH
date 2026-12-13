package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeSkillFixture(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestSkillCommandDiscoveryAcrossPlatforms(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			dir := t.TempDir()
			name := "codex"
			if goos == "windows" {
				name += ".cmd"
			}
			path := filepath.Join(dir, name)
			writeSkillFixture(t, path, "must not execute", 0755)
			if got := findSkillCommand("codex", []string{".", dir}, goos); got != path {
				t.Fatalf("found %q, want %q", got, path)
			}
			if got := findSkillCommand("./codex", []string{dir}, goos); got != "" {
				t.Fatal("relative command accepted", got)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if got := findSkillCommand("codex", []string{dir}, goos); got != "" {
				t.Fatal("removed command remains detected", got)
			}
		})
	}
	if runtime.GOOS != "windows" {
		path := filepath.Join(t.TempDir(), "codex")
		writeSkillFixture(t, path, "not executable", 0644)
		if skillExecutable(path, "darwin") || skillExecutable(path, "linux") {
			t.Fatal("non-executable file detected")
		}
	}
}

func TestSkillDiscoverySeparatesConfigurationInstallationAndReadErrors(t *testing.T) {
	home := isolatedSkillHome(t)
	writeSkillFixture(t, filepath.Join(home, ".codex", "config.toml"), "residual config", 0600)
	status := diagnoseSkillsWithDiscovery(nil, nil)["codex"]
	if status.Detected || !status.ConfigFound || status.Current {
		t.Fatal("configuration inferred installed program", status)
	}
	if _, err := (&Service{}).InstallSkill("codex"); err != nil {
		t.Fatal(err)
	}
	status = diagnoseSkillsWithDiscovery(nil, errors.New("application registry unavailable"))["codex"]
	if status.Detected || !status.Current || !strings.Contains(status.DetectionError, "registry unavailable") || status.Error != "" {
		t.Fatal("program check failure changed Skill installation state", status)
	}
	discovery := map[string]skillEvidence{"doubao": {"application", "/fixture/Doubao"}, "codex": {"command", "/fixture/codex"}}
	statuses := diagnoseSkillsWithDiscovery(discovery, nil)
	if status := statuses["doubao"]; !status.Detected || status.Current || status.Path != "" || status.InstallMode != skillInstallGuided || status.DetectionPath != "/fixture/Doubao" {
		t.Fatal("desktop app inferred Skill readiness", status)
	}
	if status := statuses["codex"]; !status.Detected || !status.Current || status.DetectionSource != "command" {
		t.Fatal(status)
	}
}

func TestWindowsSkillRegistrationValidatesExecutable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "自定义 Programs")
	executable := filepath.Join(dir, "Doubao.exe")
	writeSkillFixture(t, executable, "must not execute", 0644)
	for _, icon := range []string{"", `"` + executable + `",0`, executable + ",0"} {
		id, evidence := windowsSkillApp("豆包", dir, icon)
		if id != "doubao" || evidence.path != executable {
			t.Fatal("registered custom location was not found", id, evidence)
		}
	}
	if id, _ := windowsSkillApp("豆包浏览器", dir, ""); id != "" {
		t.Fatal("different product detected as Doubao", id)
	}
	writeSkillFixture(t, filepath.Join(dir, "Codex.exe"), "fixture", 0644)
	if id, _ := windowsSkillApp("ChatGPT", dir, ""); id != "" {
		t.Fatal("ambiguous ChatGPT product detected as Codex", id)
	}
	if err := os.Remove(executable); err != nil {
		t.Fatal(err)
	}
	if id, _ := windowsSkillApp("Doubao", dir, `"`+executable+`",0`); id != "" {
		t.Fatal("stale uninstall registration detected as installed", id)
	}
}

func TestWindowsStoreSkillIdentity(t *testing.T) {
	root := t.TempDir()
	writeSkillFixture(t, filepath.Join(root, "app", "ChatGPT.exe"), "fixture", 0644)
	manifest := `<Package><Identity Name="OpenAI.Codex"/><Applications><Application Executable="app\ChatGPT.exe"/></Applications></Package>`
	writeSkillFixture(t, filepath.Join(root, "AppxManifest.xml"), manifest, 0644)
	if id, evidence, err := windowsStoreSkillApp(root); err != nil || id != "codex" || evidence.path == "" {
		t.Fatal(id, evidence, err)
	}
	writeSkillFixture(t, filepath.Join(root, "AppxManifest.xml"), strings.ReplaceAll(manifest, "OpenAI.Codex", "OpenAI.ChatGPT"), 0644)
	if id, _, err := windowsStoreSkillApp(root); err != nil || id != "" {
		t.Fatal("different Store identity inferred as Codex", id, err)
	}
}

func TestSkillExtensionRequiresHostManifestAndActiveFiles(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".vscode", "extensions")
	name := "saoudrizwan.claude-dev-1.0.0"
	manifest := filepath.Join(root, name, "package.json")
	writeSkillFixture(t, manifest, `{"publisher":"saoudrizwan","name":"claude-dev","main":"dist/extension.js"}`, 0644)
	writeSkillFixture(t, filepath.Join(root, name, "dist", "extension.js"), "fixture", 0644)
	apps := map[string]skillEvidence{}
	if err := discoverSkillExtensions(home, apps); err != nil || apps["cline"].path != "" {
		t.Fatal("extension leftovers without editor detected", apps, err)
	}
	apps["_vscode"] = skillEvidence{"application", "/fixture/code"}
	if err := discoverSkillExtensions(home, apps); err != nil || apps["cline"].path != manifest {
		t.Fatal("installed extension missing", apps, err)
	}
	delete(apps, "cline")
	writeSkillFixture(t, filepath.Join(root, ".obsolete"), `{"`+name+`":true}`, 0644)
	if err := discoverSkillExtensions(home, apps); err != nil || apps["cline"].path != "" {
		t.Fatal("uninstalled extension detected", apps, err)
	}
}

func TestDesktopSkillEntryDiscovery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable permissions")
	}
	root, system, bin := t.TempDir(), t.TempDir(), t.TempDir()
	executable := filepath.Join(bin, "Doubao Desktop.AppImage")
	writeSkillFixture(t, executable, "must not execute", 0755)
	entry := "[Desktop Entry]\nType=Application\nName=Doubao\nExec=\"" + executable + "\" %U\n"
	writeSkillFixture(t, filepath.Join(system, "doubao.desktop"), entry, 0644)
	apps, err := scanDesktopSkillApps([]string{root, system}, []string{bin}, nil)
	if err != nil || apps["doubao"].path == "" {
		t.Fatal("registered AppImage not detected", apps, err)
	}
	writeSkillFixture(t, filepath.Join(root, "doubao.desktop"), entry+"Hidden=true\n", 0644)
	apps, err = scanDesktopSkillApps([]string{root, system}, []string{bin}, nil)
	if err != nil || apps["doubao"].path != "" {
		t.Fatal("user-hidden entry failed to override system entry", apps, err)
	}
	if err := os.Remove(filepath.Join(root, "doubao.desktop")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(executable); err != nil {
		t.Fatal(err)
	}
	apps, err = scanDesktopSkillApps([]string{root, system}, []string{bin}, nil)
	if err != nil || apps["doubao"].path != "" {
		t.Fatal("stale AppImage shortcut detected", apps, err)
	}
}

func TestDesktopSkillEntryLaunchers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable permissions")
	}
	bin, flatpak := t.TempDir(), t.TempDir()
	for _, name := range []string{"env", "flatpak", "warp", "sh"} {
		writeSkillFixture(t, filepath.Join(bin, name), "must not execute", 0755)
	}
	for _, test := range []struct {
		exec, tryExec string
		want          bool
	}{
		{"warp %U", "", true}, {"env FOO=bar warp %U", "", true},
		{"warp", "missing-program", false}, {"\"unterminated", "", false},
		{"sh -c warp", "", false}, {"flatpak run dev.warp.Warp", "", false},
	} {
		t.Run(test.exec+test.tryExec, func(t *testing.T) {
			entry := map[string]string{"Type": "Application", "Exec": test.exec, "TryExec": test.tryExec}
			if got := desktopSkillExecutable(entry, []string{bin}, []string{flatpak}) != ""; got != test.want {
				t.Fatalf("launchable = %v, want %v", got, test.want)
			}
		})
	}
	writeSkillFixture(t, filepath.Join(flatpak, "app", "dev.warp.Warp", "aarch64", "stable", "active", "metadata"), "fixture", 0644)
	entry := map[string]string{"Type": "Application", "Exec": "flatpak run --branch=stable dev.warp.Warp %U"}
	if desktopSkillExecutable(entry, []string{bin}, []string{flatpak}) == "" {
		t.Fatal("deployed Flatpak not detected")
	}
}
