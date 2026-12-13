//go:build windows

package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func configureCLIPath(home, dir string) ([]string, error) {
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, ";\r\n\x00") {
		return nil, errors.New("CLI 安装目录不能包含 PATH 分隔符或换行")
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return nil, err
	}
	defer key.Close()
	original, valueType, err := key.GetStringValue("Path")
	exists := err == nil
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return nil, err
	}
	parts := filepath.SplitList(original)
	updated := []string{dir}
	for _, part := range parts {
		if !strings.EqualFold(filepath.Clean(part), filepath.Clean(dir)) {
			updated = append(updated, part)
		}
	}
	value := strings.Join(updated, ";")
	var backups []string
	if value != original {
		backup, err := os.CreateTemp(home, ".wingsh-path-backup-*.json")
		if err != nil {
			return nil, err
		}
		backups = append(backups, backup.Name())
		err = json.NewEncoder(backup).Encode(struct {
			Exists bool   `json:"exists"`
			Type   uint32 `json:"type"`
			Path   string `json:"path"`
		}{exists, valueType, original})
		if err = errors.Join(err, backup.Sync(), backup.Close()); err != nil {
			return backups, err
		}
		current, currentType, err := key.GetStringValue("Path")
		if (exists && (err != nil || current != original || currentType != valueType)) || (!exists && !errors.Is(err, registry.ErrNotExist)) {
			return backups, errors.New("用户 PATH 在安装期间发生变化，请重试")
		}
		if valueType == registry.EXPAND_SZ {
			err = key.SetExpandStringValue("Path", value)
		} else {
			err = key.SetStringValue("Path", value)
		}
		if err != nil {
			return backups, err
		}
	}
	// New Explorer-launched processes need the user environment change broadcast;
	// already-running terminals and AI tools retain their existing environment.
	message, err := windows.UTF16PtrFromString("Environment")
	if err != nil {
		return backups, err
	}
	send := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	var result uintptr
	ok, _, callErr := send.Call(0xffff, 0x001a, 0, uintptr(unsafe.Pointer(message)), 0x0002, 5000, uintptr(unsafe.Pointer(&result)))
	if ok == 0 {
		return backups, fmt.Errorf("用户 PATH 已保存，但无法通知桌面环境更新：%w", callErr)
	}
	return backups, nil
}

func registryPath(root registry.Key, name string) (string, error) {
	key, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, kind, err := key.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil || kind != registry.EXPAND_SZ {
		return value, err
	}
	source, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return "", err
	}
	n, err := windows.ExpandEnvironmentStrings(source, nil, 0)
	if err != nil {
		return "", err
	}
	buffer := make([]uint16, n)
	if _, err = windows.ExpandEnvironmentStrings(source, &buffer[0], n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buffer), nil
}

func lookupShellCLI() (string, error) {
	machine, err := registryPath(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`)
	if err != nil {
		return "", err
	}
	user, err := registryPath(registry.CURRENT_USER, `Environment`)
	if err != nil {
		return "", err
	}
	for _, dir := range filepath.SplitList(machine + ";" + user) {
		if !filepath.IsAbs(dir) {
			continue
		}
		file := filepath.Join(dir, "wingsh.exe")
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
			return file, nil
		}
	}
	return "", errors.New("用户 PATH 尚未找到 wingsh；安装 / 更新 CLI 将自动配置 PATH")
}
