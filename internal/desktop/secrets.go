package desktop

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
	"wingsh/internal/core"
	"wingsh/internal/protocol"
)

func (s *Service) UnlockProjectSecrets() error { return s.core.UnlockProjectSecrets() }

// The webview submits key names only for file values. Paths are selected
// here, not supplied by an AI manifest, CLI caller or browser form.
func (s *Service) DecideProjectSecrets(input core.SecretDecision) error {
	files := map[string][]byte{}
	defer func() {
		for _, b := range files {
			clear(b)
		}
	}()
	if len(input.Files) > 32 {
		return protocol.Fail("INVALID_ARGUMENT", "机密文件数量超限")
	}
	total := 0
	for _, key := range input.Files {
		if files[key] != nil {
			return protocol.Fail("INVALID_ARGUMENT", "重复的文件键")
		}
		app := application.Get()
		if app == nil {
			return protocol.Fail("CAPABILITY_UNSUPPORTED", "需要桌面文件选择器")
		}
		dialog := app.Dialog.OpenFile().SetTitle(s.tr("选择机密文件", "Choose secret file") + " · " + key).CanChooseFiles(true).CanChooseDirectories(false)
		if win := app.Window.Current(); win != nil {
			dialog.AttachToWindow(win)
		}
		path, err := dialog.PromptForSingleSelection()
		if err != nil || path == "" {
			return protocol.Fail("CANCELLED", "未选择文件，没有保存任何更改")
		}
		b, err := readSecretFile(path)
		if err != nil {
			return err
		}
		files[key] = b
		total += len(b)
		if total > 32<<20 {
			return protocol.Fail("QUOTA_EXCEEDED", "单次机密文件合计不能超过 32 MiB")
		}
	}
	return s.core.DecideProjectSecrets(input, files)
}

func readSecretFile(path string) ([]byte, error) {
	fail := protocol.Fail("INVALID_ARGUMENT", "请选择非空、非链接且不超过 16 MiB 的普通文件")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > protocol.MaxFileBytes {
		return nil, fail
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fail
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, fail
	}
	b, err := io.ReadAll(io.LimitReader(f, protocol.MaxFileBytes+1))
	if err != nil || int64(len(b)) != info.Size() {
		clear(b)
		return nil, fail
	}
	return b, nil
}

// No destination path or cleartext is supplied by the WebView. A zero count
// is cancellation by the user in the native save dialog.
func (s *Service) ExportSecretBundle(workspace, environment string, selected []core.SecretBundleSelection, password string) (int, error) {
	path, err := chooseBundleDestination("wingsh-secrets.wingsh")
	if err != nil || path == "" {
		return 0, err
	}
	if !strings.EqualFold(filepath.Ext(path), ".wingsh") {
		return 0, protocol.Fail("INVALID_ARGUMENT", s.tr("请使用 .wingsh 扩展名", "Use the .wingsh file extension"))
	}
	sealed, err := s.core.ExportSecretBundle(workspace, environment, selected, password)
	if err != nil {
		return 0, err
	}
	defer clear(sealed)
	if err = saveEncryptedBundle(path, sealed); err != nil {
		return 0, err
	}
	return len(selected), nil
}

func (s *Service) PreviewSecretBundle(path, password string) (core.SecretBundlePreview, error) {
	return s.core.PreviewSecretBundle(path, password)
}

func (s *Service) ImportSecretBundle(path, password, digest, workspace, environment string, selected []core.SecretBundleSelection) (int, error) {
	return s.core.ImportSecretBundle(path, password, digest, workspace, environment, selected)
}
