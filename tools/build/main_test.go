package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBuildTargets(t *testing.T) {
	native := runtime.GOOS + "/" + runtime.GOARCH
	for _, value := range []string{native, "windows/amd64"} {
		if _, err := parseBuildTargets(value); err != nil {
			t.Fatal(value, err)
		}
	}
	for _, value := range []string{"", "windows", "windows/386", "windows/arm64", "darwin/arm64/extra", "windows/amd64,windows/amd64"} {
		if _, err := parseBuildTargets(value); err == nil {
			t.Fatal("invalid targets accepted", value)
		}
	}
	foreign := "linux/amd64"
	if runtime.GOOS == "linux" {
		foreign = "darwin/arm64"
	}
	if _, err := parseBuildTargets(foreign); err == nil {
		t.Fatal("native-only target accepted on the wrong host", foreign)
	}
}

func TestMacBundleFailedReplacementRestoresPrevious(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS app replacement")
	}
	dir := t.TempDir()
	current := filepath.Join(dir, "WingSH.app")
	if err := os.Mkdir(current, 0755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(current, "previous-build")
	if err := os.WriteFile(marker, []byte("previous-build"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := replaceMacBundle(filepath.Join(dir, "missing-stage"), current); err == nil {
		t.Fatal("missing replacement reported as published")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "previous-build" {
		t.Fatal("failed replacement damaged previous app", err)
	}
}

func TestMacBundleReplacementRequiresStoppedProcess(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS app replacement")
	}
	bundle := filepath.Join(t.TempDir(), "WingSH.app")
	if err := ensureMacBundleStopped(bundle); err != nil {
		t.Fatal("first build", err)
	}
	exe := filepath.Join(bundle, "Contents", "MacOS", "wingsh-desktop")
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := copyExecutable("/bin/sleep", exe); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	if err := ensureMacBundleStopped(bundle); err == nil || !strings.Contains(err.Error(), "彻底退出") {
		t.Fatalf("running bundle must be preserved: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if err := ensureMacBundleStopped(bundle); err != nil {
		t.Fatal("stopped bundle should be replaceable", err)
	}
}

func TestSourceDigestIncludesVTAndIgnoresFinderMetadata(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"assets/icon", "cmd", "internal", "frontend/src", "tools/build", "skills", "third_party/vt"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum", "frontend/package.json", "frontend/package-lock.json", "frontend/index.html", "frontend/vite.config.ts", "frontend/tsconfig.json", "third_party/vt/screen.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	first, err := sourceDigestAt(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "internal/.DS_Store"), []byte("finder metadata"), 0644); err != nil {
		t.Fatal(err)
	}
	second, err := sourceDigestAt(root)
	if err != nil || second != first {
		t.Fatal("Finder metadata changed build identity", err)
	}
	if err = os.WriteFile(filepath.Join(root, "third_party/vt/screen.go"), []byte("changed terminal behavior"), 0644); err != nil {
		t.Fatal(err)
	}
	third, err := sourceDigestAt(root)
	if err != nil || third == first {
		t.Fatal("VT implementation missing from build identity", err)
	}
}
