package desktop

import (
	"context"
	"debug/macho"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"wingsh/internal/protocol"
)

const macDesktop = "Contents/MacOS/wingsh-desktop"

func prepareMacUpdate(ctx context.Context, image, version, dataDir string) (func(bool) error, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		return nil, errors.New("UPDATE_LOCATION")
	}
	app, ok := strings.CutSuffix(exe, "/"+macDesktop)
	if !ok || !strings.HasSuffix(app, ".app") ||
		strings.Contains(app, "/AppTranslocation/") {
		return nil, errors.New("UPDATE_LOCATION")
	}
	original, err := os.Lstat(app)
	if err != nil || !original.IsDir() || checkMacBundle(ctx, app, protocol.AppVersion) != nil {
		return nil, errors.New("UPDATE_LOCATION")
	}

	// Staging beside the installed app makes a single atomic exchange possible.
	stage, err := os.MkdirTemp(filepath.Dir(app), ".wingsh-update-")
	if err != nil {
		return nil, errors.New("UPDATE_LOCATION")
	}
	next := filepath.Join(stage, "WingSH.app")
	if err := copyMacUpdate(ctx, image, next); err != nil {
		log.Print("prepare update: ", errors.Join(err, os.RemoveAll(stage)))
		if ctx.Err() != nil {
			return nil, updateError(ctx.Err())
		}
		return nil, errors.New("UPDATE_PREPARE")
	}
	if err := verifyMacUpdate(ctx, next, version); err != nil {
		log.Print("verify update: ", errors.Join(err, os.RemoveAll(stage)))
		return nil, errors.New("UPDATE_INVALID")
	}
	return func(commit bool) error {
		if !commit {
			return os.RemoveAll(stage)
		}
		return exchangeMacUpdate(app, next, original, func() error {
			// The old process still exists in the shutdown callback. Ask Launch
			// Services for a new instance with the same data directory.
			launch, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return macCommand(launch, "/usr/bin/open", "-n", app, "--args", "-data-dir", dataDir)
		})
	}, nil
}

func macCommand(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func copyMacUpdate(ctx context.Context, image, next string) (err error) {
	dir, err := os.MkdirTemp("", "wingsh-image-")
	if err != nil {
		return err
	}
	// Never recursively remove a mount point if detach fails.
	defer func() { err = errors.Join(err, os.Remove(dir)) }()
	mount := filepath.Join(dir, "volume")
	if err = macCommand(ctx, "/usr/bin/hdiutil", "attach", "-readonly", "-nobrowse", "-noautoopen", "-mountpoint", mount, image); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if detachErr := macCommand(cleanup, "/usr/bin/hdiutil", "detach", mount); detachErr != nil {
			err = errors.Join(err, detachErr)
			return
		}
		if removeErr := os.Remove(mount); !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	source := filepath.Join(mount, "WingSH.app")
	if info, e := os.Lstat(source); e != nil || !info.IsDir() {
		return errors.New("missing WingSH.app in disk image")
	}
	return macCommand(ctx, "/usr/bin/ditto", source, next)
}

func checkMacBundle(ctx context.Context, app, version string) error {
	plist := filepath.Join(app, "Contents", "Info.plist")
	out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plist).Output()
	if err != nil {
		return err
	}
	var info struct {
		CFBundleIdentifier, CFBundleExecutable, CFBundleShortVersionString, CFBundleVersion string
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return err
	}
	if info.CFBundleIdentifier != "io.wingsh.desktop" || info.CFBundleExecutable != "wingsh-desktop" ||
		info.CFBundleShortVersionString != version || info.CFBundleVersion != version {
		return errors.New("unexpected WingSH bundle identity or version")
	}
	return nil
}

func verifyMacUpdate(ctx context.Context, app, version string) error {
	if err := checkMacBundle(ctx, app, version); err != nil {
		return err
	}
	bin := filepath.Join(app, macDesktop)
	info, err := os.Lstat(bin)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return errors.New("missing WingSH executable")
	}
	file, err := macho.Open(bin)
	if err != nil {
		return err
	}
	defer file.Close()
	if file.Type != macho.TypeExec || (runtime.GOARCH == "arm64" && file.Cpu != macho.CpuArm64) ||
		(runtime.GOARCH == "amd64" && file.Cpu != macho.CpuAmd64) {
		return errors.New("incompatible WingSH executable")
	}
	return macCommand(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", app)
}

func exchangeMacUpdate(app, next string, original os.FileInfo, launch func() error) (err error) {
	stage := filepath.Dir(next)
	defer func() {
		if stage != "" {
			err = errors.Join(err, os.RemoveAll(stage))
		}
	}()
	current, err := os.Lstat(app)
	if err != nil || !os.SameFile(current, original) {
		return errors.New("WingSH installation changed during update")
	}
	if err := unix.RenamexNp(app, next, unix.RENAME_SWAP); err != nil {
		return err
	}
	if err := launch(); err != nil {
		if rollback := unix.RenamexNp(app, next, unix.RENAME_SWAP); rollback != nil {
			stage = "" // Keep the previous app for manual recovery.
			return fmt.Errorf("%w; rollback failed: %v; previous app: %s", err, rollback, next)
		}
		return fmt.Errorf("restored previous WingSH: %w", err)
	}
	return nil
}
