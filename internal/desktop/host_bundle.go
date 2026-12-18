package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
	"wingsh/internal/core"
	"wingsh/internal/platform"
	"wingsh/internal/protocol"
)

func (s *Service) ExportHostBundle(ids []string, password string) (core.HostBundleResult, error) {
	path, err := chooseBundleDestination("wingsh-hosts.wingsh")
	if err != nil || path == "" {
		return core.HostBundleResult{}, err
	}
	sealed, result, err := s.core.ExportHostBundle(ids, password)
	if err != nil {
		return core.HostBundleResult{}, err
	}
	defer clear(sealed)
	if err = saveEncryptedBundle(path, sealed); err != nil {
		return core.HostBundleResult{}, err
	}
	result.Path = path
	return result, nil
}

func chooseBundleDestination(filename string) (string, error) {
	app := application.Get()
	if app == nil {
		return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "桌面保存窗口不可用")
	}
	dialog := app.Dialog.SaveFile().
		SetFilename(filename).AddFilter("WingSH", "*.wingsh")
	if win := app.Window.Current(); win != nil {
		dialog.AttachToWindow(win)
	}
	return dialog.PromptForSingleSelection()
}

// Only encrypted data reaches the temporary file. A failed write leaves an
// existing export untouched and never produces a partially valid destination.
func saveEncryptedBundle(path string, sealed []byte) error {
	// Never change the path after the native dialog has confirmed overwrite:
	// appending an extension could replace a different, unconfirmed file.
	if !strings.EqualFold(filepath.Ext(path), ".wingsh") {
		return errors.New("Save the host bundle with a .wingsh extension")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".wingsh-bundle-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err = platform.RestrictPrivatePath(file.Name(), false); err != nil {
		return err
	}
	if _, err = file.Write(sealed); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (s *Service) PreviewHostBundle(path, password string) (core.HostBundlePreview, error) {
	return s.core.PreviewHostBundle(path, password)
}

func (s *Service) ImportHostBundle(path, password, digest string, ids []string, workspaceID string) (core.HostBundleResult, error) {
	return s.core.ImportHostBundle(path, password, digest, ids, workspaceID)
}
