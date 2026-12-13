package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"wingsh/internal/protocol"
	"wingsh/internal/update"
)

func goBinary() string {
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	return filepath.Join(runtime.GOROOT(), "bin", "go"+suffix)
}

func execute(cmd *exec.Cmd) error {
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(cmd.Path), err)
	}
	return nil
}

func run(name string, args ...string) error {
	if name == "go" {
		name = goBinary()
	}
	return execute(exec.Command(name, args...))
}

type updateSource struct{ repo, key string }

func main() {
	var source updateSource
	flag.StringVar(&source.repo, "update-repo", os.Getenv("WINGSH_UPDATE_REPO"), "public GitHub owner/repository")
	flag.StringVar(&source.key, "update-public-key", os.Getenv("WINGSH_UPDATE_PUBLIC_KEY"), "base64 Ed25519 public key")
	target := flag.String("target", runtime.GOOS+"/"+runtime.GOARCH, "comma-separated targets, e.g. darwin/arm64,windows/amd64")
	flag.Parse()
	targets, err := parseBuildTargets(*target)
	if err == nil && flag.NArg() != 0 {
		err = fmt.Errorf("unexpected arguments: %v", flag.Args())
	}
	if err == nil {
		err = buildReleases(targets, source)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type buildTarget struct{ OS, Arch string }

func parseBuildTargets(value string) ([]buildTarget, error) {
	var targets []buildTarget
	seen := map[buildTarget]bool{}
	for _, entry := range strings.Split(value, ",") {
		goos, arch, ok := strings.Cut(strings.TrimSpace(entry), "/")
		target := buildTarget{goos, arch}
		if !ok || (goos != "darwin" && goos != "windows" && goos != "linux") || (arch != "amd64" && arch != "arm64") || (goos == "windows" && arch != "amd64") {
			return nil, fmt.Errorf("unsupported build target: %q", entry)
		}
		if goos != "windows" && (goos != runtime.GOOS || arch != runtime.GOARCH) {
			return nil, fmt.Errorf("%s requires a native build host of the same architecture", entry)
		}
		if seen[target] {
			return nil, fmt.Errorf("duplicate build target: %s", entry)
		}
		seen[target] = true
		targets = append(targets, target)
	}
	return targets, nil
}

func buildReleases(targets []buildTarget, source updateSource) error {
	if source.repo != "" || source.key != "" {
		if _, err := update.PublicKey(source.repo, source.key); err != nil {
			return err
		}
	}
	if _, err := os.Stat("go.mod"); err != nil {
		return fmt.Errorf("请在项目根目录运行: %w", err)
	}
	npm := "npm"
	if runtime.GOOS == "windows" {
		npm = "npm.cmd"
	}
	tools := []string{npm}
	for _, target := range targets {
		switch target.OS {
		case "darwin":
			tools = append(tools, "python3", "codesign", "ditto", "hdiutil", "lipo", "SetFile", "swift", "xattr")
			if err := ensureMacBundleStopped(filepath.Join("bin", "WingSH.app")); err != nil {
				return err
			}
		case "windows":
			tools = append(tools, "makensis")
			if _, err := windowsExtractor(); err != nil {
				return err
			}
		case "linux":
			tools = append(tools, "python3", "wails3", "unsquashfs", "mksquashfs", "dpkg-query")
		}
	}
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			return fmt.Errorf("required build tool %s: %w", tool, err)
		}
	}
	data, err := os.ReadFile("frontend/package.json")
	if err != nil {
		return err
	}
	var frontend struct{ Version string }
	if err = json.Unmarshal(data, &frontend); err != nil {
		return err
	}
	if frontend.Version != protocol.AppVersion {
		return fmt.Errorf("frontend version %s differs from application version %s", frontend.Version, protocol.AppVersion)
	}
	for _, args := range [][]string{{"ci"}, {"run", "build"}} {
		cmd := exec.Command(npm, args...)
		cmd.Dir = "frontend"
		if err = execute(cmd); err != nil {
			return err
		}
	}
	buildID, err := source.digest()
	if err != nil {
		return err
	}
	if err = os.MkdirAll("bin/releases", 0755); err != nil {
		return err
	}
	work, err := os.MkdirTemp("bin", ".wingsh-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	notices := filepath.Join(work, "THIRD_PARTY_NOTICES.txt")
	if err = run("go", "run", "./tools/licenses", "-out", notices); err != nil {
		return err
	}
	var artifacts []string
	for _, target := range targets {
		dir := filepath.Join(work, target.OS+"-"+target.Arch)
		if err = os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if err = copyExecutable(notices, filepath.Join(dir, "THIRD_PARTY_NOTICES.txt")); err != nil {
			return err
		}
		fmt.Printf("Building %s/%s %s (%s)\n", target.OS, target.Arch, protocol.AppVersion, buildID)
		if err = buildTargetRelease(dir, target, buildID, source); err != nil {
			return err
		}
		files, err := filepath.Glob(filepath.Join(dir, "releases", "WingSH-*"))
		if err != nil || len(files) == 0 {
			return fmt.Errorf("no release artifacts for %s/%s: %v", target.OS, target.Arch, err)
		}
		artifacts = append(artifacts, files...)
	}
	// Detect edits made during compilation before replacing any published package.
	currentID, err := source.digest()
	if err != nil {
		return err
	}
	if currentID != buildID {
		return fmt.Errorf("source files changed during the build; packages were not published")
	}
	for _, target := range targets {
		if target.OS != runtime.GOOS || target.Arch != runtime.GOARCH {
			continue
		}
		dir := filepath.Join(work, target.OS+"-"+target.Arch)
		if target.OS == "darwin" {
			if err = replaceMacBundle(filepath.Join(dir, "WingSH.app"), filepath.Join("bin", "WingSH.app")); err != nil {
				return err
			}
		}
		for _, name := range append(componentNames(target.OS), "THIRD_PARTY_NOTICES.txt") {
			if err = copyExecutable(filepath.Join(dir, name), filepath.Join("bin", name)); err != nil {
				return err
			}
		}
	}
	for _, file := range artifacts {
		published := filepath.Join("bin", "releases", filepath.Base(file))
		// Rename preserves the macOS DMG file's custom icon resource fork.
		if err = os.Rename(file, published); err != nil {
			return err
		}
		data, err := os.ReadFile(published)
		if err != nil {
			return err
		}
		fmt.Printf("%s  %d bytes  SHA256 %x\n", published, len(data), sha256.Sum256(data))
	}
	return nil
}

func componentNames(goos string) []string {
	suffix := ""
	if goos == "windows" {
		suffix = ".exe"
	}
	return []string{"wingsh" + suffix, "wingsh-privacy-worker" + suffix, "wingsh-desktop" + suffix}
}

func buildTargetRelease(dir string, target buildTarget, buildID string, source updateSource) error {
	flags := "-X wingsh/internal/buildinfo.ID=" + buildID
	names := componentNames(target.OS)
	for i, pkg := range []string{"./cmd/wingsh", "./cmd/privacy-worker", "./cmd/desktop"} {
		args := []string{"build", "-trimpath"}
		linker := flags
		if i == 2 {
			worker, err := os.ReadFile(filepath.Join(dir, names[1]))
			if err != nil {
				return err
			}
			linker = desktopLinkerFlags(target.OS, flags+fmt.Sprintf(" -X wingsh/internal/privacymodel.WorkerSHA=%x", sha256.Sum256(worker)))
			if source.repo != "" {
				linker += " -X wingsh/internal/desktop.updateRepository=" + source.repo + " -X wingsh/internal/desktop.updatePublicKey=" + source.key
			}
			args = append(args, "-tags", "production")
		}
		path := filepath.Join(dir, names[i])
		args = append(args, "-ldflags="+linker, "-o", path, pkg)
		cmd := exec.Command(goBinary(), args...)
		cmd.Env = append(os.Environ(), "GOOS="+target.OS, "GOARCH="+target.Arch)
		if target.OS == "windows" {
			cmd.Env = append(cmd.Env, "CGO_ENABLED=0")
		} else {
			cmd.Env = append(cmd.Env, "CGO_ENABLED=1")
		}
		if target.OS == "darwin" {
			cmd.Env = append(cmd.Env, "MACOSX_DEPLOYMENT_TARGET=13.0")
			for _, key := range []string{"CGO_CFLAGS", "CGO_CXXFLAGS"} {
				value := os.Getenv(key)
				if value == "" {
					value = "-O2 -g"
				}
				cmd.Env = append(cmd.Env, key+"="+value+" -mmacosx-version-min=13.0")
			}
		}
		if err := execute(cmd); err != nil {
			return err
		}
		if target.OS == "darwin" && i < 2 {
			if err := run("codesign", "--force", "--sign", "-", path); err != nil {
				return err
			}
		} else if target.OS == "windows" {
			if err := stampWindowsExecutable(path); err != nil {
				return err
			}
		}
	}
	if err := verifyReleaseComponents(dir, target, buildID, source); err != nil {
		return err
	}
	switch target.OS {
	case "darwin":
		if err := bundleMac(dir); err != nil {
			return err
		}
		return run("python3", "tools/build/package-macos.py", "--app", filepath.Join(dir, "WingSH.app"),
			"--output-dir", filepath.Join(dir, "releases"), "--arch", target.Arch)
	case "windows":
		return bundleWindows(dir, target.Arch)
	default:
		return run("python3", "tools/build/package-linux.py", "--input-dir", dir,
			"--output-dir", filepath.Join(dir, "releases"), "--arch", target.Arch, "--version", protocol.AppVersion)
	}
}

func desktopLinkerFlags(goos, flags string) string {
	switch goos {
	case "windows":
		return flags + " -H=windowsgui"
	case "darwin":
		return flags + " -extldflags=-mmacosx-version-min=13.0"
	default:
		return flags
	}
}

func (source updateSource) digest() (string, error) {
	id, err := sourceDigestAt(".")
	if err != nil || source.repo == "" {
		return id, err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(id+"\x00"+source.repo+"\x00"+source.key))), nil
}

func sourceDigestAt(base string) (string, error) {
	files := []string{"go.mod", "go.sum", "frontend/package.json", "frontend/package-lock.json", "frontend/index.html", "frontend/vite.config.ts", "frontend/tsconfig.json"}
	for _, root := range []string{"assets/icon", "cmd", "internal", "frontend/src", "tools/build", "skills", "third_party/vt"} {
		if err := filepath.WalkDir(filepath.Join(base, root), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules" || entry.Name() == "dist" {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !entry.IsDir() && !strings.HasSuffix(path, ".log") && !strings.HasSuffix(path, ".test") && !strings.HasSuffix(path, ".tmp") {
				relative, err := filepath.Rel(base, path)
				if err != nil {
					return err
				}
				files = append(files, relative)
			}
			return nil
		}); err != nil {
			return "", err
		}
	}
	sort.Strings(files)
	hash := sha256.New()
	for _, path := range files {
		data, err := os.ReadFile(filepath.Join(base, path))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "%s\x00%d\x00", filepath.ToSlash(path), len(data))
		hash.Write(data)
	}
	return fmt.Sprintf("sha256:%x", hash.Sum(nil)), nil
}

func bundleMac(binDir string) error {
	stage, err := os.MkdirTemp(binDir, ".WingSH-stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	contents := filepath.Join(stage, "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(contents, "Resources"), 0755); err != nil {
		return err
	}
	notices, err := os.ReadFile(filepath.Join(binDir, "THIRD_PARTY_NOTICES.txt"))
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(contents, "Resources/THIRD_PARTY_NOTICES.txt"), notices, 0644); err != nil {
		return err
	}
	icon, err := os.ReadFile("assets/icon/AppIcon.icns")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(contents, "Resources/AppIcon.icns"), icon, 0644); err != nil {
		return err
	}
	info := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>io.wingsh.desktop</string>
<key>CFBundleExecutable</key><string>wingsh-desktop</string>
<key>CFBundleName</key><string>WingSH</string>
<key>CFBundleDisplayName</key><string>WingSH</string>
<key>CFBundleIconFile</key><string>AppIcon</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleDevelopmentRegion</key><string>en</string>
<key>CFBundleLocalizations</key><array><string>en</string><string>zh-Hans</string></array>
<key>CFBundleShortVersionString</key><string>%s</string>
<key>CFBundleVersion</key><string>%s</string>
<key>NSHighResolutionCapable</key><true/>
<key>NSPrincipalClass</key><string>NSApplication</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
</dict></plist>`, protocol.AppVersion, protocol.AppVersion)
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(info), 0644); err != nil {
		return err
	}
	for _, name := range []string{"wingsh-desktop", "wingsh-privacy-worker", "wingsh"} {
		if err := copyExecutable(filepath.Join(binDir, name), filepath.Join(contents, "MacOS", name)); err != nil {
			return err
		}
	}
	if out, err := exec.Command("codesign", "--force", "--sign", "-", stage).CombinedOutput(); err != nil {
		return fmt.Errorf("sign app: %w\n%s", err, out)
	}
	return replaceMacBundle(stage, filepath.Join(binDir, "WingSH.app"))
}

func replaceMacBundle(stage, current string) error {
	if err := ensureMacBundleStopped(current); err != nil {
		return err
	}
	backup, err := os.MkdirTemp(filepath.Dir(current), ".WingSH-previous-")
	if err != nil {
		return err
	}
	previous := filepath.Join(backup, "WingSH.app")
	hadOld := false
	if _, err := os.Stat(current); err == nil {
		if err = os.Rename(current, previous); err != nil {
			os.RemoveAll(backup)
			return err
		}
		hadOld = true
	} else if !os.IsNotExist(err) {
		os.RemoveAll(backup)
		return err
	}
	if err = os.Rename(stage, current); err != nil {
		if hadOld {
			if restoreErr := os.Rename(previous, current); restoreErr != nil {
				return fmt.Errorf("replace app: %v; restore failed: %w; previous app retained at %s", err, restoreErr, previous)
			}
		}
		os.RemoveAll(backup)
		return err
	}
	return os.RemoveAll(backup)
}

func ensureMacBundleStopped(bundle string) error {
	exe := filepath.Join(bundle, "Contents", "MacOS", "wingsh-desktop")
	if _, err := os.Stat(exe); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	// Removing the running bundle prevents AppKit's file panel service from
	// resolving its caller's code identity. Check again immediately before swap.
	out, err := exec.Command("/usr/sbin/lsof", "-a", "-d", "txt", "-t", "--", exe).CombinedOutput()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && len(out) == 0 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("检查应用运行状态失败：%w\n%s", err, out)
	}
	if len(out) > 0 {
		return fmt.Errorf("请先彻底退出 %s 再重新打包（进程 %s）；关闭窗口后应用仍可能在托盘中运行", bundle, strings.TrimSpace(string(out)))
	}
	return nil
}

func copyExecutable(source, destination string) error {
	src, err := os.Open(source)
	if err != nil {
		return err
	}
	defer src.Close()
	// Replace the executable atomically so rebuilding does not truncate the
	// inode mapped by an already-running desktop process.
	dst, err := os.CreateTemp(filepath.Dir(destination), ".wingsh-build-*")
	if err != nil {
		return err
	}
	defer os.Remove(dst.Name())
	if err = dst.Chmod(0755); err == nil {
		_, err = io.Copy(dst, src)
	}
	closeErr := dst.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(dst.Name(), destination)
}
