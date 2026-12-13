//go:build !windows

package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const pathBlockStart = "# >>> WingSH CLI PATH >>>"
const pathBlockEnd = "# <<< WingSH CLI PATH <<<"

func userShell() (string, error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		} else {
			shell = "/bin/sh"
		}
	}
	if !filepath.IsAbs(shell) {
		return "", errors.New("用户 Shell 路径必须为绝对路径")
	}
	switch filepath.Base(shell) {
	case "zsh", "bash", "sh", "dash", "fish":
		return shell, nil
	default:
		return "", fmt.Errorf("暂不支持自动配置 Shell：%s", shell)
	}
}

// Read the user's actual startup environment rather than the Finder process's
// inherited PATH. Markers isolate our result from shell startup banners.
func shellValue(shell, marker, script string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-lic", script)
	cmd.WaitDelay = 200 * time.Millisecond
	var out, stderr diagnosticBuffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("无法检查用户 Shell：%w", err)
	}
	prefix := []byte("\x00" + marker + "\x00")
	index := bytes.LastIndex(out.Bytes(), prefix)
	if index < 0 {
		return "", errors.New("用户 Shell 未返回可识别的检查结果")
	}
	value := out.Bytes()[index+len(prefix):]
	end := bytes.IndexByte(value, 0)
	if end < 0 {
		return "", errors.New("用户 Shell 检查结果不完整")
	}
	return string(value[:end]), nil
}

func lookupShellCLI() (string, error) {
	shell, err := userShell()
	if err != nil {
		return "", err
	}
	script := `printf '\000WINGSH_PATH\000%s\000' "$(command -v wingsh)"`
	if filepath.Base(shell) == "fish" {
		script = `printf '\000WINGSH_PATH\000%s\000' (command -s wingsh)`
	}
	path, err := shellValue(shell, "WINGSH_PATH", script)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", errors.New("用户 Shell 尚未找到 wingsh；安装 / 更新 CLI 将自动配置 PATH")
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("用户 Shell 中的 wingsh 不是绝对路径，请检查同名别名或函数")
	}
	return path, nil
}

func configureCLIPath(home, dir string) ([]string, error) {
	shell, err := userShell()
	if err != nil {
		return nil, err
	}
	configDir := home
	if filepath.Base(shell) == "zsh" {
		configDir, err = shellValue(shell, "WINGSH_ZDOTDIR", `printf '\000WINGSH_ZDOTDIR\000%s\000' "${ZDOTDIR-$HOME}"`)
		if err != nil {
			return nil, err
		}
	} else if filepath.Base(shell) == "fish" {
		configDir = os.Getenv("XDG_CONFIG_HOME")
		if configDir == "" {
			configDir = filepath.Join(home, ".config")
		}
	}
	files, block, err := shellPathConfig(home, dir, shell, configDir, os.Getenv("ZDOTDIR"))
	if err != nil {
		return nil, err
	}
	var backups []string
	for _, file := range files {
		backup, err := updateShellPathConfig(file, block)
		if backup != "" {
			backups = append(backups, backup)
		}
		if err != nil {
			return backups, fmt.Errorf("配置 %s 失败：%w", file, err)
		}
	}
	return backups, nil
}

func shellPathConfig(home, dir, shell, configDir, initialZDotDir string) ([]string, string, error) {
	if !filepath.IsAbs(home) || !filepath.IsAbs(dir) || strings.ContainsAny(dir, ":\r\n\x00") {
		return nil, "", errors.New("CLI 安装目录不能包含 PATH 分隔符或换行")
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	quoted := quote(dir)
	block := pathBlockStart + "\ncase \"$PATH\" in\n  " + quoted + "|" + quoted + ":*) ;;\n  *) export PATH=" + quoted + "${PATH:+\":$PATH\"} ;;\nesac\n" + pathBlockEnd
	var files []string
	switch filepath.Base(shell) {
	case "zsh":
		if !filepath.IsAbs(configDir) {
			return nil, "", errors.New("ZDOTDIR 必须为绝对路径")
		}
		if initialZDotDir == "" {
			initialZDotDir = home
		}
		if !filepath.IsAbs(initialZDotDir) {
			return nil, "", errors.New("ZDOTDIR 必须为绝对路径")
		}
		// zshenv covers noninteractive AI commands; the later files restore
		// precedence after login path_helper and interactive PATH customizations.
		files = []string{filepath.Join(initialZDotDir, ".zshenv"), filepath.Join(configDir, ".zprofile"), filepath.Join(configDir, ".zshrc")}
	case "bash":
		profile := filepath.Join(home, ".profile")
		for _, name := range []string{".bash_profile", ".bash_login", ".profile"} {
			candidate := filepath.Join(home, name)
			if _, err := os.Lstat(candidate); err == nil {
				profile = candidate
				break
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, "", err
			}
		}
		files = []string{profile, filepath.Join(home, ".bashrc")}
	case "sh", "dash":
		files = []string{filepath.Join(home, ".profile")}
	case "fish":
		if !filepath.IsAbs(configDir) {
			return nil, "", errors.New("XDG_CONFIG_HOME 必须为绝对路径")
		}
		quoted = "'" + strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(dir) + "'"
		block = pathBlockStart + "\nif test \"$PATH[1]\" != " + quoted + "\n    set -gx PATH " + quoted + " $PATH\nend\n" + pathBlockEnd
		files = []string{filepath.Join(configDir, "fish", "config.fish")}
	default:
		return nil, "", fmt.Errorf("暂不支持自动配置 Shell：%s", shell)
	}
	return files, block, nil
}

// Update only our marked block. Back up existing contents and retain symlinks
// used by dotfile managers; refuse special files or concurrent edits.
func updateShellPathConfig(file, block string) (string, error) {
	if info, err := os.Lstat(file); err == nil && info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(file)
		if err != nil {
			return "", err
		}
		file = resolved
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	info, err := os.Lstat(file)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var original []byte
	mode := os.FileMode(0644)
	if exists {
		if !info.Mode().IsRegular() || info.Size() > 1<<20 || info.Mode().Perm()&0200 == 0 {
			return "", errors.New("Shell 配置不是可写普通文件或超过 1 MiB，未执行修改")
		}
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		original, err = io.ReadAll(io.LimitReader(f, (1<<20)+1))
		err = errors.Join(err, f.Close())
		if err != nil {
			return "", fmt.Errorf("无法完整读取 Shell 配置，未执行修改：%w", err)
		}
		if len(original) > 1<<20 {
			return "", errors.New("Shell 配置超过 1 MiB，未执行修改")
		}
		mode = info.Mode().Perm()
	}
	text := string(original)
	start, end := strings.Index(text, pathBlockStart), strings.Index(text, pathBlockEnd)
	var updated string
	if start >= 0 || end >= 0 {
		if start < 0 || end < start || strings.Count(text, pathBlockStart) != 1 || strings.Count(text, pathBlockEnd) != 1 {
			return "", errors.New("WingSH PATH 配置标记不完整，未改动原文件")
		}
		updated = text[:start] + block + text[end+len(pathBlockEnd):]
	} else {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		updated = text + block + "\n"
	}
	if updated == string(original) {
		return "", nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		return "", err
	}
	backupPath := ""
	if exists {
		backup, err := os.CreateTemp(filepath.Dir(file), filepath.Base(file)+".wingsh-backup-*")
		if err != nil {
			return "", err
		}
		backupPath = backup.Name()
		_, err = backup.Write(original)
		if err = errors.Join(err, backup.Sync(), backup.Close()); err != nil {
			return backupPath, err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".wingsh-path-*")
	if err != nil {
		return backupPath, err
	}
	defer os.Remove(tmp.Name())
	_, err = io.WriteString(tmp, updated)
	err = errors.Join(err, tmp.Chmod(mode), tmp.Sync(), tmp.Close())
	if err != nil {
		return backupPath, err
	}
	current, err := os.Lstat(file)
	if exists {
		if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
			return backupPath, errors.New("Shell 配置在安装期间发生变化，请重试")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return backupPath, errors.New("Shell 配置在安装期间发生变化，请重试")
	}
	return backupPath, os.Rename(tmp.Name(), file)
}
