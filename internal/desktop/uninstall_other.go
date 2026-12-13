//go:build !windows

package desktop

import "errors"

func windowsUninstallerPath() (string, error) {
	return "", errors.New("Windows uninstaller is unavailable on this platform")
}

func launchWindowsUninstaller(string, int) error {
	return errors.New("Windows uninstaller is unavailable on this platform")
}
