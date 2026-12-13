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
	directory, _, err := normalizeDirectory(value)
	return directory, err
}

func normalizeDirectory(value string) (string, os.FileInfo, error) {
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() {
		return "", nil, fmt.Errorf("工作区路径必须为存在的目录: %s", value)
	}
	return filepath.Clean(real), info, nil
}

func Contains(root, directory string) bool {
	rel, err := filepath.Rel(root, directory)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
