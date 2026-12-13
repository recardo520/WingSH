package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"wingsh/internal/buildinfo"
	"wingsh/internal/platform"
	skillassets "wingsh/skills"
)

type Diagnostics struct {
	Desktop    buildinfo.Info             `json:"desktop"`
	CLI        buildinfo.Info             `json:"cli"`
	DataDir    string                     `json:"data_dir"`
	CLIPath    string                     `json:"cli_path"`
	CLISource  string                     `json:"cli_source,omitempty"`
	CLIError   string                     `json:"cli_error,omitempty"`
	ShellError string                     `json:"shell_error,omitempty"`
	Match      bool                       `json:"match"`
	Skills     map[string]SkillDiagnostic `json:"skills"`
}

type SkillDiagnostic struct {
	Source          string `json:"source"`
	Name            string `json:"name"`
	Icon            string `json:"icon"`
	Order           int    `json:"order"`
	InstallMode     string `json:"install_mode"`
	Detected        bool   `json:"detected"`
	DetectionSource string `json:"detection_source,omitempty"`
	DetectionPath   string `json:"detection_path,omitempty"`
	DetectionError  string `json:"detection_error,omitempty"`
	ConfigFound     bool   `json:"config_found,omitempty"`
	Path            string `json:"path"`
	Status          string `json:"status"`
	Current         bool   `json:"current"`
	Modified        bool   `json:"modified"`
	Error           string `json:"error,omitempty"`
}

func diagnoseSkills() map[string]SkillDiagnostic {
	discovery, err := discoverSkillTools()
	return diagnoseSkillsWithDiscovery(discovery, err)
}

func diagnoseSkillsWithDiscovery(discovery map[string]skillEvidence, discoveryErr error) map[string]SkillDiagnostic {
	result := make(map[string]SkillDiagnostic)
	for order, target := range skillTargets {
		status := SkillDiagnostic{Name: target.name, Icon: target.icon, Order: order, InstallMode: target.installMode, Status: "missing", Source: "tool"}
		if evidence := discovery[target.id]; target.id != universalSkillTargetID {
			status.Detected = evidence.path != ""
			status.DetectionSource, status.DetectionPath = evidence.source, evidence.path
			if !status.Detected && discoveryErr != nil {
				status.DetectionError = discoveryErr.Error()
			}
		}
		if target.installMode != skillInstallDirect {
			result[target.id] = status
			continue
		}
		dir, config, err := resolvedSkillDirectory(target)
		if target.id != universalSkillTargetID {
			var configErr error
			status.ConfigFound, configErr = skillConfigFound(config)
			if configErr != nil {
				if status.DetectionError != "" {
					status.DetectionError += "; "
				}
				status.DetectionError += configErr.Error()
			}
		}
		var content []byte
		if err == nil {
			status.Path = filepath.Join(dir, "SKILL.md")
			if target.id == universalSkillTargetID || target.id == "zed" {
				status.Source = "global"
			}
			content, err = readInstalledSkill(status.Path)
			// Gemini, OpenClaw and Amp rank the common global directory above
			// their native user directory when both contain the same skill.
			globalFirst := target.id == "gemini" || target.id == "openclaw" || target.id == "amp"
			if supportsGlobalSkill(target.id) && (errors.Is(err, os.ErrNotExist) || (err == nil && globalFirst)) {
				globalDir, globalErr := skillInstallDirectory(universalSkillTargetID)
				if globalErr != nil {
					err = globalErr
				} else {
					globalContent, readErr := readInstalledSkill(filepath.Join(globalDir, "SKILL.md"))
					if !errors.Is(readErr, os.ErrNotExist) {
						dir, content, err = globalDir, globalContent, readErr
						status.Path, status.Source = filepath.Join(globalDir, "SKILL.md"), "global"
					}
				}
			}
		}
		if err == nil {
			status.Current = bytes.Equal(content, skillassets.WingSH)
			status.Status = "update"
			status.Modified = !status.Current && !skillIsManaged(dir, content)
			if status.Current {
				status.Status = "installed"
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			status.Status = "error"
			status.Error = err.Error()
		}
		result[target.id] = status
	}
	return result
}

type diagnosticBuffer struct{ bytes.Buffer }

func (b *diagnosticBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 16<<10 {
		return 0, errors.New("CLI 版本输出超过 16 KiB")
	}
	return b.Buffer.Write(p)
}

func (s *Service) Diagnostics() Diagnostics {
	var candidates []string
	if home, err := os.UserHomeDir(); err == nil {
		if installed, err := cliInstallPath(home); err == nil {
			candidates = append(candidates, installed)
		}
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, "/opt/homebrew/bin/wingsh", "/usr/local/bin/wingsh")
	}
	shellPath, shellErr := lookupShellCLI()
	return s.diagnosticsWithShell(candidates, shellPath, shellErr)
}

func (s *Service) diagnostics(candidates []string) Diagnostics {
	return s.diagnosticsWithShell(candidates, "", nil)
}

func (s *Service) diagnosticsWithShell(candidates []string, shellPath string, shellErr error) (d Diagnostics) {
	d = Diagnostics{Desktop: buildinfo.Current(), DataDir: s.core.DataDirectory()}
	discovery, discoveryErr := discoverSkillTools()
	s.mu.Lock()
	d.Skills = diagnoseSkillsWithDiscovery(discovery, discoveryErr)
	syncError := s.cliSyncError
	s.mu.Unlock()
	defer func() {
		// The caller must see startup update failures even when version probing
		// succeeds; the actual shell-selected executable stays authoritative.
		if syncError != "" {
			if d.CLIError != "" {
				d.CLIError += "; "
			}
			d.CLIError += syncError
		}
	}()
	if shellErr != nil {
		d.ShellError = shellErr.Error()
	}
	path, err := exec.LookPath("wingsh")
	if shellPath != "" {
		// A user shell may select a different (including outdated) executable
		// than a desktop process launched by Finder. Its result is authoritative.
		path, err, d.CLISource = shellPath, nil, "shell"
	} else if err == nil {
		d.CLISource = "path"
	} else if errors.Is(err, exec.ErrNotFound) {
		// Finder-launched apps may not inherit the user's shell PATH. Keep a
		// successful PATH match authoritative, even if that CLI is outdated.
		for _, candidate := range candidates {
			if found, lookupErr := exec.LookPath(candidate); lookupErr == nil {
				path, err, d.CLISource = found, nil, "common_install"
				break
			}
		}
	}
	if err != nil {
		d.CLIError = err.Error()
		return d
	}
	d.CLIPath = path
	d.CLI, err = readCLIVersion(path)
	if err != nil {
		d.CLIError = err.Error()
		return d
	}
	d.Match = d.Desktop.BuildID != "development" && d.Desktop.BuildID != "" && d.Desktop == d.CLI
	return d
}

func readCLIVersion(path string) (buildinfo.Info, error) {
	var info buildinfo.Info
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version", "--json")
	platform.BackgroundCommand(cmd)
	var out diagnosticBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return info, errors.New("读取 CLI 版本失败: " + err.Error())
	}
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		return info, errors.New("CLI 未返回可识别的版本信息: " + err.Error())
	}
	return info, nil
}
