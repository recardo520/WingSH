package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Each installation target owns one destination directory.
type skillTarget struct {
	id, name, icon, command, env, config string
	installMode                          string
	manualGuide                          string
}

const (
	skillInstallDirect     = "direct"
	skillInstallGuided     = "guided"
	universalSkillTargetID = "universal"
)

func directSkillTarget(id, name, icon, command, env, config string) skillTarget {
	return skillTarget{
		id: id, name: name, icon: icon, command: command, env: env, config: config,
		installMode: skillInstallDirect,
	}
}

func guidedSkillTarget(id, name, icon, manualGuide string) skillTarget {
	return skillTarget{id: id, name: name, icon: icon, installMode: skillInstallGuided, manualGuide: manualGuide}
}

var skillTargets = []skillTarget{
	directSkillTarget(universalSkillTargetID, "通用 Agent Skills", "", "", "", ".agents"),
	directSkillTarget("claude", "Claude Code", "claude-code.svg", "claude", "CLAUDE_CONFIG_DIR", ".claude"),
	directSkillTarget("codex", "Codex", "codex.svg", "codex", "CODEX_HOME", ".codex"),
	directSkillTarget("gemini", "Gemini CLI", "gemini-cli.svg", "gemini", "", ".gemini"),
	// https://docs.grok.com/build/agents-window/skills
	directSkillTarget("grok", "Grok Build", "grok-build.svg", "grok", "", ".cursor"),
	directSkillTarget("opencode", "OpenCode", "opencode.svg", "opencode", "OPENCODE_CONFIG_DIR", ".config/opencode"),
	directSkillTarget("openclaw", "OpenClaw", "openclaw.svg", "openclaw", "", ".openclaw"),
	directSkillTarget("cline", "Cline", "cline.svg", "", "", ".cline"),
	directSkillTarget("hermes", "Hermes", "hermes.png", "hermes", "HERMES_HOME", ".hermes"),
	directSkillTarget("pi", "Pi", "pi.svg", "pi", "PI_CODING_AGENT_DIR", ".pi/agent"),
	directSkillTarget("minimax", "MiniMax Code", "minimax-code.svg", "mcode", "", ".minimax"),
	// https://www.kimi.com/code/docs/en/kimi-code-cli/customization/skills.html
	directSkillTarget("kimi", "Kimi Code", "kimi-code.svg", "kimi", "KIMI_CODE_HOME", ".kimi-code"),
	directSkillTarget("deepseek", "DeepSeek Harness", "deepseek-harness.svg", "dsh", "DSH_HOME", ".dsh"),
	// https://antigravity.google/docs/skills/
	directSkillTarget("antigravity", "Antigravity", "antigravity.svg", "agy", "", ".gemini/config"),
	directSkillTarget("copilot", "GitHub Copilot", "github-copilot.svg", "copilot", "", ".copilot"),
	directSkillTarget("codebuddy", "CodeBuddy", "codebuddy.svg", "codebuddy", "CODEBUDDY_CONFIG_DIR", ".codebuddy"),
	// WorkBuddy's desktop engine uses its own configuration home.
	directSkillTarget("workbuddy", "WorkBuddy", "workbuddy.svg", "workbuddy", "WORKBUDDY_CONFIG_DIR", ".workbuddy"),
	directSkillTarget("zcode", "ZCode", "zcode.png", "zcode", "", ".zcode"),
	directSkillTarget("zed", "Zed", "zed.svg", "zed", "", ".config/zed"),
	directSkillTarget("amp", "Amp", "amp.svg", "amp", "", ".config/amp"),
	directSkillTarget("qwen", "Qwen Code", "qwen-code.svg", "qwen", "", ".qwen"),
	directSkillTarget("warp", "Warp", "warp.svg", "warp", "", ".warp"),
	directSkillTarget("goose", "Goose", "goose.svg", "goose", "", ".config/goose"),
	directSkillTarget("kiro", "Kiro", "kiro.svg", "kiro", "", ".kiro"),
	directSkillTarget("qoder", "Qoder", "qoder.svg", "qoder", "", ".qoder"),
	directSkillTarget("trae", "TRAE", "trae.svg", "", "", ".trae"),
	directSkillTarget("kilo", "Kilo Code", "kilo.svg", "kilo", "", ".kilo"),
	guidedSkillTarget("doubao", "豆包", "doubao.svg", "Open Doubao Work's plugin/skills import flow and install this content as a Skill. If it requires local commands, a plugin runtime, or a CLI connector, explain that this Skill file does not connect Wingsh CLI and stop short of claiming WingSH operations work."),
}

func findSkillTarget(id string) (skillTarget, error) {
	for _, target := range skillTargets {
		if target.id == id {
			return target, nil
		}
	}
	return skillTarget{}, errors.New("SKILL_UNKNOWN_TARGET")
}

func skillDirectory(target skillTarget, home string, getenv func(string) string) (string, string, error) {
	if target.installMode != skillInstallDirect {
		return "", "", errors.New("SKILL_TARGET_REQUIRES_GUIDED_INSTALL")
	}
	config := filepath.Join(home, filepath.FromSlash(target.config))
	if target.env != "" && getenv(target.env) != "" {
		config = getenv(target.env)
	}
	if target.id == "opencode" && getenv(target.env) == "" && getenv("XDG_CONFIG_HOME") != "" {
		config = filepath.Join(getenv("XDG_CONFIG_HOME"), "opencode")
	}
	if !filepath.IsAbs(config) {
		return "", "", fmt.Errorf("SKILL_CONFIG_DIRECTORY_NOT_ABSOLUTE: %s", config)
	}
	if target.id == "zed" {
		return filepath.Join(home, ".agents", "skills", "wingsh"), config, nil
	}
	return filepath.Join(config, "skills", "wingsh"), config, nil
}

func resolvedSkillDirectory(target skillTarget) (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	return skillDirectory(target, home, os.Getenv)
}

func skillInstallDirectory(id string) (string, error) {
	target, err := findSkillTarget(id)
	if err != nil {
		return "", err
	}
	dir, _, err := resolvedSkillDirectory(target)
	return dir, err
}

func skillConfigFound(config string) (bool, error) {
	if config == "" {
		return false, nil
	}
	entries, err := os.ReadDir(config)
	if err == nil {
		for _, entry := range entries {
			if entry.Name() != "skills" {
				return true, nil
			}
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return false, err
}

// Only the common ~/.agents directory is shared; vendor directories stay scoped
// to their installation target. These tools document user-level .agents support.
func supportsGlobalSkill(id string) bool {
	switch id {
	case "codex", "gemini", "grok", "opencode", "openclaw", "pi", "minimax",
		"kimi", "deepseek", "zcode", "copilot", "zed", "amp", "qwen", "warp", "goose", "kiro":
		return true
	}
	return false
}
