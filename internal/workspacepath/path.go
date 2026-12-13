// Package workspacepath gives desktop saves and CLI discovery the same local
// directory identity for matching desktop-configured project bindings.
package workspacepath

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func Normalize(value string) (string, error) {
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("工作区路径必须为存在的目录: %s", value)
	}
	return filepath.Clean(real), nil
}

func Contains(root, directory string) bool {
	rel, err := filepath.Rel(root, directory)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
