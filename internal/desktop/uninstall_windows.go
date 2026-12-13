//go:build windows

package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func windowsUninstallerPath() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate WingSH executable: %w", err)
	}
	if !strings.EqualFold(filepath.Base(executable), "wingsh-desktop.exe") {
		return "", fmt.Errorf("WingSH is not running from its installed Windows application")
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\WingSH`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", fmt.Errorf("WingSH uninstall registration is unavailable: %w", err)
	}
	installDir, _, err := key.GetStringValue("InstallLocation")
	key.Close()
	if err != nil {
		return "", fmt.Errorf("read WingSH installation location: %w", err)
	}
	executableDir, err := filepath.Abs(filepath.Dir(executable))
	if err != nil {
		return "", err
	}
	installDir, err = filepath.Abs(installDir)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Clean(executableDir), filepath.Clean(installDir)) {
		return "", fmt.Errorf("running WingSH does not match its registered install location")
	}
	path := filepath.Join(installDir, "uninstall.exe")
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("find WingSH uninstaller: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("WingSH uninstaller is not a regular file")
	}
	return path, nil
}

func launchWindowsUninstaller(path string, parentPID int) error {
	cmd := exec.Command(path, "/WAITPID="+strconv.Itoa(parentPID))
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := cmd.Process.Release(); err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		return err
	}
	return nil
}
