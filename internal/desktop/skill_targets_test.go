package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	skillassets "wingsh/skills"
)

func isolatedSkillHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, target := range skillTargets {
		if target.env != "" {
			t.Setenv(target.env, "")
		}
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	return home
}

func TestSkillTargetDirectoryRules(t *testing.T) {
	home := t.TempDir()
	expected := map[string]string{
		"universal": ".agents",
		"claude":    ".claude", "codex": ".codex", "gemini": ".gemini", "grok": ".cursor",
		"opencode": ".config/opencode", "openclaw": ".openclaw", "cline": ".cline", "hermes": ".hermes", "pi": ".pi/agent", "minimax": ".minimax",
		"kimi": ".kimi-code", "deepseek": ".dsh", "antigravity": ".gemini/config", "copilot": ".copilot",
		"codebuddy": ".codebuddy", "workbuddy": ".workbuddy", "zcode": ".zcode",
		"zed": ".agents", "amp": ".config/amp", "qwen": ".qwen", "warp": ".warp", "goose": ".config/goose",
		"kiro": ".kiro", "qoder": ".qoder", "trae": ".trae", "kilo": ".kilo",
	}
	for _, target := range skillTargets {
		t.Run(target.id, func(t *testing.T) {
			dirs, _, err := skillDirectory(target, home, func(string) string { return "" })
			if target.installMode == skillInstallGuided {
				if err == nil || dirs != "" {
					t.Fatalf("guided target unexpectedly has an automatic install path: %v %v", dirs, err)
				}
				return
			}
			if err != nil || dirs != filepath.Join(home, filepath.FromSlash(expected[target.id]), "skills", "wingsh") {
				t.Fatalf("%v %v", dirs, err)
			}
			if target.env != "" {
				custom := filepath.Join(home, "custom")
				dirs, _, err = skillDirectory(target, home, func(key string) string {
					if key == target.env {
						return custom
					}
					return ""
				})
				if err != nil || dirs != filepath.Join(custom, "skills", "wingsh") {
					t.Fatalf("override ignored: %v %v", dirs, err)
				}
				if _, _, err = skillDirectory(target, home, func(key string) string {
					if key == target.env {
						return "relative"
					}
					return ""
				}); err == nil {
					t.Fatal("relative override accepted")
				}
			}
		})
	}
	opencode, _ := findSkillTarget("opencode")
	dirs, _, err := skillDirectory(opencode, home, func(key string) string {
		if key == "XDG_CONFIG_HOME" {
			return filepath.Join(home, "xdg")
		}
		return ""
	})
	if err != nil || dirs != filepath.Join(home, "xdg", "opencode", "skills", "wingsh") {
		t.Fatal(dirs, err)
	}
}

func TestSkillGlobalAvailabilityAndToolDirectoryOwnership(t *testing.T) {
	isolatedSkillHome(t)
	t.Setenv("PATH", t.TempDir())
	service := &Service{}
	if _, err := service.InstallSkill("claude"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"codex", "minimax", "opencode", "cline"} {
		if diagnoseSkillsWithDiscovery(nil, nil)[id].Current {
			t.Fatalf("%s inherited Claude's private installation", id)
		}
	}
	global, err := service.InstallSkill("universal")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range skillTargets {
		status := diagnoseSkillsWithDiscovery(nil, nil)[target.id]
		if supportsGlobalSkill(target.id) && (!status.Current || status.Source != "global" || status.Path != global.Path) {
			t.Fatalf("%s did not discover its global Skill: %+v", target.id, status)
		}
	}
	if status := diagnoseSkillsWithDiscovery(nil, nil)["claude"]; !status.Current || status.Source != "tool" {
		t.Fatal(status)
	}
	if diagnoseSkillsWithDiscovery(nil, nil)["cline"].Current {
		t.Fatal("global Skill reported installed for unsupported tool")
	}
	local, err := service.InstallSkill("codex")
	if err != nil || local.Path == global.Path {
		t.Fatal(local, err)
	}
	if status := diagnoseSkillsWithDiscovery(nil, nil)["codex"]; !status.Current || status.Source != "tool" || status.Path != local.Path {
		t.Fatal(status)
	}
	preview, err := service.PreviewSkillChange("codex")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RemoveSkill("codex", preview.SHA256); err != nil {
		t.Fatal(err)
	}
	if status := diagnoseSkillsWithDiscovery(nil, nil)["codex"]; !status.Current || status.Source != "global" || status.Path != global.Path {
		t.Fatal(status)
	}
	preview, err = service.PreviewSkillChange("universal")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RemoveSkill("universal", preview.SHA256); err != nil {
		t.Fatal(err)
	}
	statuses := diagnoseSkillsWithDiscovery(nil, nil)
	if statuses["codex"].Current || statuses["minimax"].Current || !statuses["claude"].Current {
		t.Fatal("global uninstall affected private installation or retained global status")
	}
}

func TestSkillGlobalVersionAndNativePrecedence(t *testing.T) {
	isolatedSkillHome(t)
	service := &Service{}
	global, err := service.InstallSkill("universal")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"codex", "gemini", "openclaw", "amp"} {
		local, err := service.InstallSkill(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(local.Path, []byte("custom native instructions"), 0600); err != nil {
			t.Fatal(err)
		}
		status := diagnoseSkillsWithDiscovery(nil, nil)[id]
		if id == "codex" {
			if status.Current || !status.Modified || status.Source != "tool" {
				t.Fatal(status)
			}
		} else if !status.Current || status.Source != "global" || status.Path != global.Path {
			t.Fatal(status)
		}
	}
	if err := os.WriteFile(global.Path, []byte("previous global instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	status := diagnoseSkillsWithDiscovery(nil, nil)["minimax"]
	if status.Current || status.Status != "update" || !status.Modified || status.Source != "global" {
		t.Fatal(status)
	}
	if err := os.Remove(global.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(global.Path, 0700); err != nil {
		t.Fatal(err)
	}
	status = diagnoseSkillsWithDiscovery(nil, nil)["minimax"]
	if status.Status != "error" || status.Current || status.Source != "global" {
		t.Fatal(status)
	}
}

func TestSkillReviewUpdateRemovePreservesUserFiles(t *testing.T) {
	home := isolatedSkillHome(t)
	dir := filepath.Join(home, ".claude", "skills", "wingsh")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "SKILL.md")
	write := func(content []byte) {
		t.Helper()
		if err := os.WriteFile(file, content, 0644); err != nil {
			t.Fatal(err)
		}
	}
	write([]byte("user instructions"))
	service := &Service{}
	if _, err := service.InstallSkill("claude"); err == nil || !strings.Contains(err.Error(), "SKILL_REVIEW_REQUIRED") {
		t.Fatal("custom content overwritten", err)
	}
	preview, err := service.PreviewSkillChange("claude")
	if err != nil || preview.Existing != "user instructions" || preview.Proposed != string(skillassets.WingSH) {
		t.Fatal(preview, err)
	}
	write([]byte("edited after preview"))
	if _, err := service.UpdateSkill("claude", preview.SHA256); err == nil || !strings.Contains(err.Error(), "SKILL_CHANGED") {
		t.Fatal("stale update accepted", err)
	}
	if err := service.RemoveSkill("claude", preview.SHA256); err == nil {
		t.Fatal("stale removal accepted")
	}
	preview, err = service.PreviewSkillChange("claude")
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.UpdateSkill("claude", preview.SHA256)
	if err != nil || result.Backup == "" {
		t.Fatal(result, err)
	}
	if content, err := os.ReadFile(result.Backup); err != nil || string(content) != "edited after preview" {
		t.Fatal("backup differs", err)
	}
	if !skillIsManaged(dir, skillassets.WingSH) {
		t.Fatal("ownership receipt missing")
	}
	// Simulate a previously installed version using its matching receipt.
	write([]byte("previous WingSH version"))
	if err := os.WriteFile(filepath.Join(dir, skillReceipt), []byte(skillHash([]byte("previous WingSH version"))), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = service.InstallSkill("claude"); err != nil {
		t.Fatal("managed update required unnecessary review", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "personal.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err = service.PreviewSkillChange("claude")
	if err != nil {
		t.Fatal(err)
	}
	if err = service.RemoveSkill("claude", preview.SHA256); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("Skill was not removed", err)
	}
	for _, path := range []string{filepath.Join(dir, "personal.txt"), result.Backup} {
		if _, err = os.Stat(path); err != nil {
			t.Fatal("unrelated file removed", err)
		}
	}
}

func TestSkillChangesRejectLinkedTargets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires host privileges")
	}
	home := isolatedSkillHome(t)
	source := filepath.Join(home, "source.md")
	if err := os.WriteFile(source, []byte("linked content"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".claude", "skills", "wingsh")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, filepath.Join(dir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	service := &Service{}
	preview, err := service.PreviewSkillChange("claude")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateSkill("claude", preview.SHA256); err == nil {
		t.Fatal("linked Skill overwritten")
	}
	if err := service.RemoveSkill("claude", preview.SHA256); err == nil {
		t.Fatal("linked Skill removed")
	}
	content, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(content, []byte("linked content")) {
		t.Fatal("link source changed", err)
	}
}

func TestEachSkillTargetInstallsAndRemovesInIsolation(t *testing.T) {
	for _, target := range skillTargets {
		t.Run(target.id, func(t *testing.T) {
			isolatedSkillHome(t)
			t.Setenv("PATH", t.TempDir())
			service := &Service{}
			if target.installMode == skillInstallGuided {
				if _, err := service.InstallSkill(target.id); err == nil {
					t.Fatal("guided target was automatically installed")
				}
				status := diagnoseSkillsWithDiscovery(nil, nil)[target.id]
				if status.InstallMode != skillInstallGuided || status.Current || status.Status != "missing" || status.Path != "" {
					t.Fatalf("guided target presented as directly configured: %+v", status)
				}
				return
			}
			result, err := service.InstallSkill(target.id)
			if err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(result.Path)
			if err != nil || !bytes.Equal(content, skillassets.WingSH) {
				t.Fatal("installed content differs", err)
			}
			status := diagnoseSkillsWithDiscovery(nil, nil)[target.id]
			if !status.Current || status.Status != "installed" || status.Path != result.Path {
				t.Fatalf("invalid verification: %+v", status)
			}
			for id, other := range diagnoseSkillsWithDiscovery(nil, nil) {
				if id != target.id && other.Current && !((target.id == universalSkillTargetID || target.id == "zed") && (supportsGlobalSkill(id) || id == universalSkillTargetID)) {
					t.Fatalf("installing %s marked %s installed", target.id, id)
				}
			}
			again, err := service.InstallSkill(target.id)
			if err != nil || again.Backup != "" {
				t.Fatal("repeat install changed existing content", again, err)
			}
			preview, err := service.PreviewSkillChange(target.id)
			if err != nil {
				t.Fatal(err)
			}
			if err := service.RemoveSkill(target.id, preview.SHA256); err != nil {
				t.Fatal(err)
			}
			if status := diagnoseSkillsWithDiscovery(nil, nil)[target.id]; status.Current || status.Status != "missing" {
				t.Fatalf("removed Skill still current: %+v", status)
			}
		})
	}
}

func TestSkillSetupPromptIncludesExactEmbeddedSkillAndHonestImportBoundary(t *testing.T) {
	home := isolatedSkillHome(t)
	direct, err := (&Service{}).SkillSetupPrompt("codex")
	if err != nil || !strings.Contains(direct, filepath.Join(home, ".codex", "skills", "wingsh", "SKILL.md")) || !strings.Contains(direct, string(skillassets.WingSH)) {
		t.Fatal("direct setup prompt is incomplete", err)
	}
	if !strings.Contains(direct, "ask before replacing it") {
		t.Fatal("setup prompt does not protect existing user content")
	}
	manual, err := (&Service{}).SkillSetupPrompt("doubao")
	if err != nil || !strings.Contains(manual, "plugin/skills import flow") || !strings.Contains(manual, "does not connect Wingsh CLI") || !strings.Contains(manual, string(skillassets.WingSH)) {
		t.Fatal("guided import prompt overstates the integration", err)
	}
	generic, err := (&Service{}).SkillSetupPrompt("generic")
	if err != nil || !strings.Contains(generic, "~/.agents/skills/wingsh/SKILL.md") || !strings.Contains(generic, "use its built-in import flow") || !strings.Contains(generic, string(skillassets.WingSH)) {
		t.Fatal("generic-tool setup prompt is incomplete", err)
	}
	for _, prompt := range []string{direct, manual, generic} {
		header, payload, begin := strings.Cut(prompt, "<<<WINGSH_SKILL_MD_BEGIN>>>\n")
		body, _, end := strings.Cut(payload, "<<<WINGSH_SKILL_MD_END>>>")
		if !begin || !end || body != string(skillassets.WingSH) || !strings.Contains(header, skillHash(skillassets.WingSH)) {
			t.Fatal("copying the marked payload would install a different Skill")
		}
	}
}

func TestUniversalSkillTargetUsesSharedDirectoryWithoutBecomingAToolReader(t *testing.T) {
	home := isolatedSkillHome(t)
	result, err := (&Service{}).InstallSkill(universalSkillTargetID)
	if err != nil || result.Path != filepath.Join(home, ".agents", "skills", "wingsh", "SKILL.md") {
		t.Fatal("universal Skill was not installed at its exact global path", result, err)
	}
	status := diagnoseSkillsWithDiscovery(nil, nil)[universalSkillTargetID]
	if !status.Current || status.Detected || status.Path != result.Path {
		t.Fatalf("universal install was conflated with tool detection: %+v", status)
	}
}

func TestSkillReceiptDirectoryCannotCausePartialMutation(t *testing.T) {
	home := isolatedSkillHome(t)
	dir := filepath.Join(home, ".claude", "skills", "wingsh")
	if err := os.MkdirAll(filepath.Join(dir, skillReceipt), 0700); err != nil {
		t.Fatal(err)
	}
	service := &Service{}
	if _, err := service.InstallSkill("claude"); err == nil || err.Error() != "SKILL_NOT_REGULAR_FILE" {
		t.Fatal("invalid receipt accepted", err)
	}
	file := filepath.Join(dir, "SKILL.md")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("file published despite invalid receipt", err)
	}
	original := []byte("personal instructions")
	if err := os.WriteFile(file, original, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateSkill("claude", skillHash(original)); err == nil {
		t.Fatal("updated despite invalid receipt")
	}
	if err := service.RemoveSkill("claude", skillHash(original)); err == nil {
		t.Fatal("removed despite invalid receipt")
	}
	if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, original) {
		t.Fatal("existing file changed", err)
	}
}

func TestSkillRejectsLinkedSkillsParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires host privileges")
	}
	home := isolatedSkillHome(t)
	config := filepath.Join(home, ".claude")
	outside := t.TempDir()
	if err := os.Mkdir(config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(config, "skills")); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Service{}).InstallSkill("claude"); err == nil || err.Error() != "SKILL_SYMLINK" {
		t.Fatal("linked parent accepted", err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal("wrote to linked directory", entries, err)
	}
}
