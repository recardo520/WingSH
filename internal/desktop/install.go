package desktop

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"wingsh/internal/buildinfo"
)

type InstallResult struct {
	Path           string   `json:"path"`
	Backup         string   `json:"backup,omitempty"`
	Notice         string   `json:"notice"`
	PathConfigured bool     `json:"path_configured,omitempty"`
	PathError      string   `json:"path_error,omitempty"`
	PathBackups    []string `json:"path_backups,omitempty"`
}

func cliInstallPath(home string) (string, error) {
	if runtime.GOOS == "windows" {
		dir, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, "WingSH", "bin", "wingsh.exe"), nil
	}
	return filepath.Join(home, ".local", "bin", "wingsh"), nil
}

// Desktop-only: the IPC dispatcher exposes neither this method nor a destination path.
func (s *Service) InstallCLI() (InstallResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	home, err := os.UserHomeDir()
	if err != nil {
		return InstallResult{}, err
	}
	dest, err := cliInstallPath(home)
	if err != nil {
		return InstallResult{}, err
	}
	source, err := bundledCLIPath()
	if err != nil {
		return InstallResult{}, err
	}
	result, err := installCLIWithPath(source, dest, home, buildinfo.Current())
	if err == nil {
		s.cliSyncError = ""
	}
	return result, err
}

func bundledCLIPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	name := "wingsh"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), name), nil
}

func (s *Service) syncInstalledCLI() {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Development runs must not replace a packaged CLI with an unversioned build.
	expected := buildinfo.Current()
	if expected.BuildID == "" || expected.BuildID == "development" {
		return
	}
	home, err := os.UserHomeDir()
	var source, dest string
	if err == nil {
		dest, err = cliInstallPath(home)
	}
	if err == nil {
		source, err = bundledCLIPath()
	}
	if err == nil {
		err = syncInstalledCLI(source, dest, expected)
	}
	if err != nil {
		s.cliSyncError = "自动更新 CLI 失败：" + err.Error()
	} else {
		s.cliSyncError = ""
	}
}

// Refresh only an existing standard installation. First installation and PATH
// configuration remain owned by InstallCLI; startup never rewrites shell files.
func syncInstalledCLI(source, dest string, expected buildinfo.Info) error {
	if expected.BuildID == "" || expected.BuildID == "development" {
		return nil
	}
	stat, err := os.Lstat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !stat.Mode().IsRegular() {
		return fmt.Errorf("%s 不是普通 CLI 文件，请在 AI 接入中更新 CLI", dest)
	}
	installed, err := readCLIVersion(dest)
	if err != nil {
		return err
	}
	if installed.AppVersion == "" || installed.ProtocolVersion == "" {
		return fmt.Errorf("%s 的版本信息不完整，请在 AI 接入中更新 CLI", dest)
	}
	if installed == expected {
		return nil
	}
	_, err = installCLI(source, dest, expected)
	return err
}

func installCLIWithPath(source, dest, home string, expected buildinfo.Info) (InstallResult, error) {
	result, err := installCLI(source, dest, expected)
	if err != nil {
		return result, err
	}
	result.PathBackups, err = configureCLIPath(home, filepath.Dir(dest))
	if err == nil {
		var found string
		found, err = lookupShellCLI()
		if err == nil {
			actual, actualErr := os.Stat(found)
			installed, installedErr := os.Stat(dest)
			if actualErr != nil || installedErr != nil || !os.SameFile(actual, installed) {
				err = fmt.Errorf("PATH 配置已保存，但新 Shell 仍未使用已安装的 CLI：%s", found)
			}
		}
	}
	if err != nil {
		// The binary is already installed. Report the configuration failure without
		// pretending that installation was rolled back or PATH is ready.
		result.PathError = err.Error()
		result.Notice = "CLI 已安装，但自动配置 PATH 失败。"
		return result, nil
	}
	result.PathConfigured = true
	result.Notice = "CLI 已安装并自动配置 PATH；重新打开终端或 AI 工具后生效。"
	return result, nil
}

func installCLI(source, dest string, expected buildinfo.Info) (InstallResult, error) {
	info, err := readCLIVersion(source)
	if err != nil {
		return InstallResult{}, fmt.Errorf("无法读取安装包内的 CLI，请使用完整安装包：%w", err)
	}
	if info != expected || info.BuildID == "" || info.BuildID == "development" {
		return InstallResult{}, errors.New("安装包内的 CLI 与桌面端版本不一致，未执行安装")
	}
	f, err := os.Open(source)
	if err != nil {
		return InstallResult{}, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return InstallResult{}, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > 64<<20 {
		return InstallResult{}, errors.New("安装包内的 CLI 不是有效的普通文件")
	}
	if err = os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return InstallResult{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".wingsh-install-*")
	if err != nil {
		return InstallResult{}, err
	}
	defer os.Remove(tmp.Name())
	_, copyErr := io.Copy(tmp, f)
	if copyErr == nil {
		copyErr = tmp.Chmod(0755)
	}
	if copyErr == nil {
		copyErr = tmp.Sync()
	}
	if err = errors.Join(copyErr, tmp.Close()); err != nil {
		return InstallResult{}, err
	}
	// Replace the directory entry, never truncate the target of an existing symlink.
	if err = os.Rename(tmp.Name(), dest); err != nil {
		return InstallResult{}, fmt.Errorf("安装 CLI 失败，原文件未被截断：%w", err)
	}
	return InstallResult{Path: dest, Notice: "CLI 已安装。"}, nil
}

func (s *Service) InstallSkill(target string) (InstallResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return installManagedSkill(target, "")
}

func installSkill(dir string, content []byte, expectedHash string) (InstallResult, error) {
	file := filepath.Join(dir, "SKILL.md")
	existing, err := readInstalledSkill(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return InstallResult{}, err
	}
	if expectedHash != "" && (err != nil || skillHash(existing) != expectedHash) {
		return InstallResult{}, errors.New("SKILL_CHANGED")
	}
	if err == nil && bytes.Equal(existing, content) {
		return InstallResult{Path: file, Notice: "Skill 已是当前版本。"}, nil
	}
	if err := skillWriteBoundary(dir); err != nil {
		return InstallResult{}, err
	}
	if err == nil && expectedHash == "" && !skillIsManaged(dir, existing) {
		return InstallResult{}, errors.New("SKILL_REVIEW_REQUIRED")
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		return InstallResult{}, err
	}
	result := InstallResult{Path: file, Notice: "Skill 已安装，重新打开 AI 会话后使用。"}
	if existing != nil {
		backup, err := os.CreateTemp(dir, "SKILL.md.backup-*")
		if err != nil {
			return InstallResult{}, err
		}
		_, writeErr := backup.Write(existing)
		if err = errors.Join(writeErr, backup.Close()); err != nil {
			return InstallResult{}, err
		}
		result.Backup = backup.Name()
		result.Notice += " 原 Skill 已备份至 " + result.Backup + "。"
	}
	// Prepare both files before publishing. Never mark a new version managed
	// until its content has been installed successfully.
	tmp, err := stageSkillFile(dir, content, 0644)
	if err != nil {
		return InstallResult{}, err
	}
	defer os.Remove(tmp)
	receipt, err := stageSkillFile(dir, []byte(skillHash(content)+"\n"), 0600)
	if err != nil {
		return InstallResult{}, err
	}
	defer os.Remove(receipt)
	if err := skillWriteBoundary(dir); err != nil {
		return InstallResult{}, err
	}
	// An editor may have changed the reviewed file while we staged the update.
	latest, err := readInstalledSkill(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return InstallResult{}, err
	}
	if (err == nil) != (existing != nil) || !bytes.Equal(existing, latest) {
		return InstallResult{}, errors.New("SKILL_CHANGED")
	}
	if err = os.Rename(tmp, file); err != nil {
		return InstallResult{}, err
	}
	if err = os.Rename(receipt, filepath.Join(dir, skillReceipt)); err != nil {
		return result, fmt.Errorf("Skill 已写入，但版本记录保存失败：%w", err)
	}
	return result, nil
}

func stageSkillFile(dir string, content []byte, mode os.FileMode) (string, error) {
	tmp, err := os.CreateTemp(dir, ".skill-install-*")
	if err != nil {
		return "", err
	}
	_, writeErr := tmp.Write(content)
	if writeErr == nil {
		writeErr = tmp.Chmod(mode)
	}
	if writeErr == nil {
		writeErr = tmp.Sync()
	}
	if err = errors.Join(writeErr, tmp.Close()); err != nil {
		return "", errors.Join(err, os.Remove(tmp.Name()))
	}
	return tmp.Name(), nil
}

func readInstalledSkill(file string) ([]byte, error) {
	// Stat before opening so a FIFO cannot block diagnostics.
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("SKILL_NOT_REGULAR_FILE")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("现有 Skill 不是普通文件，未执行更新")
	}
	content, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(content) > 1<<20 {
		return nil, errors.New("现有 Skill 超过 1 MiB，未执行更新")
	}
	return content, nil
}
