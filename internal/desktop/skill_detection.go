package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type skillEvidence struct{ source, path string }

type skillAppSpec struct {
	names, bundles, executables []string
}

// Desktop identities are separate from CLI names and Skill destinations.
// Claude Desktop, for example, does not establish a Claude Code installation.
var skillApps = map[string]skillAppSpec{
	"codex":       {[]string{"Codex", "ChatGPT"}, []string{"com.openai.codex"}, []string{"Codex.exe"}},
	"doubao":      {[]string{"Doubao", "豆包"}, []string{"com.bot.pc.doubao"}, []string{"Doubao.exe"}},
	"grok":        {[]string{"Cursor", "Grok Build"}, nil, []string{"Cursor.exe", "Grok.exe"}},
	"opencode":    {[]string{"OpenCode"}, nil, []string{"OpenCode.exe", "opencode.exe"}},
	"deepseek":    {[]string{"DeepSeek Harness"}, []string{"com.deepseek.dsh"}, []string{"DeepSeek Harness.exe"}},
	"antigravity": {[]string{"Antigravity"}, []string{"com.google.antigravity"}, []string{"Antigravity.exe"}},
	"codebuddy":   {[]string{"CodeBuddy"}, nil, []string{"CodeBuddy.exe"}},
	"workbuddy":   {[]string{"WorkBuddy"}, nil, []string{"WorkBuddy.exe"}},
	"zcode":       {[]string{"ZCode"}, nil, []string{"ZCode.exe"}},
	"zed":         {[]string{"Zed"}, nil, []string{"zed.exe"}},
	"warp":        {[]string{"Warp"}, nil, []string{"warp.exe"}},
	"goose":       {[]string{"Goose"}, nil, []string{"Goose.exe"}},
	"kiro":        {[]string{"Kiro"}, nil, []string{"Kiro.exe"}},
	"qoder":       {[]string{"Qoder"}, nil, []string{"Qoder.exe"}},
	"trae":        {[]string{"TRAE"}, nil, []string{"TRAE.exe"}},
	"_vscode":     {[]string{"Visual Studio Code"}, []string{"com.microsoft.VSCode"}, []string{"Code.exe"}},
	"_insiders":   {[]string{"Visual Studio Code - Insiders"}, []string{"com.microsoft.VSCodeInsiders"}, []string{"Code - Insiders.exe"}},
	"_codium":     {[]string{"VSCodium"}, nil, []string{"VSCodium.exe"}},
}

func skillAppID(name string) string {
	for id, spec := range skillApps {
		for _, alias := range spec.names {
			if strings.EqualFold(name, alias) {
				return id
			}
		}
	}
	return ""
}

func skillExecutable(path, goos string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if goos == "windows" {
		return slices.Contains([]string{".exe", ".com", ".cmd", ".bat"}, strings.ToLower(filepath.Ext(path)))
	}
	return info.Mode().Perm()&0111 != 0
}

func findSkillCommand(command string, dirs []string, goos string) string {
	if command == "" {
		return ""
	}
	suffixes := []string{""}
	if goos == "windows" {
		suffixes = []string{".exe", ".com", ".cmd", ".bat"}
	}
	if filepath.IsAbs(command) {
		if skillExecutable(command, goos) {
			return command
		}
		return ""
	}
	// A relative path from PATH or a desktop entry depends on the launcher's
	// working directory, so it cannot establish a stable installed location.
	if strings.ContainsAny(command, `/\`) {
		return ""
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, suffix := range suffixes {
			candidate := filepath.Join(dir, command+suffix)
			if skillExecutable(candidate, goos) {
				return candidate
			}
		}
	}
	return ""
}

func discoverSkillTools() (map[string]skillEvidence, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	dirs, pathErr := skillSearchPath(home)
	apps, appErr := platformSkillApps(home, dirs)
	for _, target := range skillTargets {
		if path := findSkillCommand(target.command, dirs, runtime.GOOS); path != "" {
			apps[target.id] = skillEvidence{"command", path}
		}
	}
	for id, command := range map[string]string{"_vscode": "code", "_insiders": "code-insiders", "_codium": "codium", "grok": "cursor"} {
		if path := findSkillCommand(command, dirs, runtime.GOOS); path != "" {
			apps[id] = skillEvidence{"command", path}
		}
	}
	extErr := discoverSkillExtensions(home, apps)
	return apps, errors.Join(pathErr, appErr, extErr)
}

func discoverSkillExtensions(home string, apps map[string]skillEvidence) error {
	var errs []error
	for dir, host := range map[string]string{".vscode": "_vscode", ".vscode-insiders": "_insiders", ".vscode-oss": "_codium", ".cursor": "grok", ".antigravity": "antigravity"} {
		if apps[host].path == "" {
			continue
		}
		root := filepath.Join(home, dir, "extensions")
		entries, err := os.ReadDir(root)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", root, err))
			continue
		}
		obsolete := map[string]bool{}
		data, err := os.ReadFile(filepath.Join(root, ".obsolete"))
		if err == nil {
			if err = json.Unmarshal(data, &obsolete); err != nil {
				errs = append(errs, fmt.Errorf("%s/.obsolete: %w", root, err))
				continue
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || obsolete[entry.Name()] {
				continue
			}
			for prefix, id := range map[string]string{"saoudrizwan.claude-dev-": "cline", "kilocode.kilo-code-": "kilo"} {
				if !strings.HasPrefix(entry.Name(), prefix) {
					continue
				}
				path := filepath.Join(root, entry.Name(), "package.json")
				var manifest struct{ Publisher, Name, Main string }
				data, err := os.ReadFile(path)
				if err != nil {
					errs = append(errs, err)
					continue
				}
				if json.Unmarshal(data, &manifest) != nil || manifest.Publisher+"."+manifest.Name+"-" != prefix || manifest.Main == "" {
					continue
				}
				main := filepath.Join(filepath.Dir(path), manifest.Main)
				if info, err := os.Stat(main); err == nil && info.Mode().IsRegular() {
					apps[id] = skillEvidence{"extension", path}
				}
			}
		}
	}
	return errors.Join(errs...)
}
