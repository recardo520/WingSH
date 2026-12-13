package desktop

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"wingsh/internal/protocol"
)

const sftpDesktopOpTimeout = 30 * time.Second
const sftpDesktopRecursiveDeleteTimeout = 10 * time.Minute

func (s *Service) SFTPList(p protocol.SFTPListParams) (protocol.SFTPListResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sftpDesktopOpTimeout)
	defer cancel()
	return s.core.SFTPList(ctx, p)
}

func (s *Service) SFTPMkdir(p protocol.SFTPMkdirParams) error {
	ctx, cancel := context.WithTimeout(context.Background(), sftpDesktopOpTimeout)
	defer cancel()
	return s.core.SFTPMkdir(ctx, p)
}

func (s *Service) SFTPRename(p protocol.SFTPRenameParams) error {
	ctx, cancel := context.WithTimeout(context.Background(), sftpDesktopOpTimeout)
	defer cancel()
	return s.core.SFTPRename(ctx, p)
}

func (s *Service) SFTPRemove(p protocol.SFTPRemoveParams) error {
	timeout := sftpDesktopOpTimeout
	if p.Recursive {
		timeout = sftpDesktopRecursiveDeleteTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return s.core.SFTPRemove(ctx, p)
}

func (s *Service) SFTPChmod(p protocol.SFTPChmodParams) error {
	ctx, cancel := context.WithTimeout(context.Background(), sftpDesktopOpTimeout)
	defer cancel()
	return s.core.SFTPChmod(ctx, p)
}

func (s *Service) SFTPPickUploadFiles() ([]string, error) {
	app := application.Get()
	if app == nil {
		return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "桌面文件选择窗口不可用")
	}
	dialog := app.Dialog.OpenFile().
		SetTitle(s.tr("选择要上传的文件", "Select Files to Upload")).
		CanChooseFiles(true).
		CanChooseDirectories(false)
	if win := app.Window.Current(); win != nil {
		dialog.AttachToWindow(win)
	}
	return dialog.PromptForMultipleSelection()
}

func (s *Service) SFTPPickDownloadPath(defaultName string) (string, error) {
	app := application.Get()
	if app == nil {
		return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "桌面保存窗口不可用")
	}
	name := filepath.Base(defaultName)
	if name == "" || name == "." || name == ".." || name == string(filepath.Separator) {
		name = "download"
	}
	dialog := app.Dialog.SaveFile().SetFilename(name)
	if win := app.Window.Current(); win != nil {
		dialog.AttachToWindow(win)
	}
	return dialog.PromptForSingleSelection()
}

func (s *Service) SFTPPickUploadDir() (string, error) {
	app := application.Get()
	if app == nil {
		return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "桌面目录选择窗口不可用")
	}
	dialog := app.Dialog.OpenFile().
		SetTitle(s.tr("选择要上传的文件夹", "Select Folder to Upload")).
		CanChooseFiles(false).
		CanChooseDirectories(true)
	if win := app.Window.Current(); win != nil {
		dialog.AttachToWindow(win)
	}
	return dialog.PromptForSingleSelection()
}

func (s *Service) SFTPPickDownloadDir() (string, error) {
	app := application.Get()
	if app == nil {
		return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "桌面目录选择窗口不可用")
	}
	dialog := app.Dialog.OpenFile().
		SetTitle(s.tr("选择下载保存目录", "Select Download Destination")).
		CanChooseFiles(false).
		CanChooseDirectories(true)
	if win := app.Window.Current(); win != nil {
		dialog.AttachToWindow(win)
	}
	return dialog.PromptForSingleSelection()
}

func (s *Service) SFTPUpload(p protocol.SFTPUploadParams) (protocol.SFTPTransferView, error) {
	return s.core.SFTPUpload(p)
}

func (s *Service) SFTPUploadDir(p protocol.SFTPUploadDirParams) (protocol.SFTPTransferView, error) {
	return s.core.SFTPUploadDir(p)
}

func (s *Service) SFTPDownload(p protocol.SFTPDownloadParams) (protocol.SFTPTransferView, error) {
	return s.core.SFTPDownload(p)
}

func (s *Service) SFTPDownloadDir(p protocol.SFTPDownloadDirParams) (protocol.SFTPTransferView, error) {
	return s.core.SFTPDownloadDir(p)
}

func (s *Service) SFTPTransfers(hostID string) protocol.SFTPTransferSnapshot {
	return s.core.SFTPTransfers(hostID)
}

func (s *Service) SFTPCancelTransfer(id string) (protocol.SFTPTransferView, error) {
	return s.core.SFTPCancelTransfer(id)
}

func (s *Service) SFTPResolveConflict(p protocol.SFTPResolveConflictParams) (protocol.SFTPTransferView, error) {
	return s.core.SFTPResolveConflict(p)
}

func (s *Service) SFTPRetryTransfer(id string) (protocol.SFTPTransferView, error) {
	return s.core.SFTPRetryTransfer(id)
}

func (s *Service) SFTPClearTransfers(hostID string) int {
	return s.core.SFTPClearTransfers(hostID)
}

func (s *Service) SFTPRevealLocal(localPath string) error {
	if localPath == "" || !filepath.IsAbs(localPath) {
		return protocol.Fail("INVALID_ARGUMENT", "本地路径无效")
	}
	if _, err := os.Lstat(localPath); err != nil {
		if os.IsNotExist(err) {
			return protocol.Fail("NOT_FOUND", "本地文件不存在")
		}
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", localPath)
	case "windows":
		cmd = exec.Command("explorer", "/select,"+filepath.Clean(localPath))
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(localPath))
	}
	return cmd.Start()
}
