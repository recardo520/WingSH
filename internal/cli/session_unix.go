//go:build !windows

package cli

import (
	"fmt"
	"os"
)

func checkSessionPermissions(path string, info os.FileInfo) error {
	if info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("会话文件必须为私有普通文件 (0600): %s", path)
	}
	return nil
}
func secureSessionPath(path string, directory bool) error {
	mode := os.FileMode(0600)
	if directory {
		mode = 0700
	}
	return os.Chmod(path, mode)
}
