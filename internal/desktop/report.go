package desktop

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
	"wingsh/internal/protocol"
)

func (s *Service) ReportStart(p protocol.ReportParams) (protocol.ReportPage, error) {
	return s.core.ReportStart(context.Background(), p, true)
}

func (s *Service) ReportClose(id string) { s.core.ReportClose(id, true) }

// The AI surface cannot call this method or supply a local output path.
func (s *Service) SaveReport(id string) (string, error) {
	app := application.Get()
	if app == nil {
		return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "桌面保存窗口不可用")
	}
	dialog := app.Dialog.SaveFile().SetFilename("wingsh-incident.md").AddFilter("Markdown", "*.md")
	if win := app.Window.Current(); win != nil {
		dialog.AttachToWindow(win)
	}
	name, err := dialog.PromptForSingleSelection()
	if err != nil || name == "" {
		return "", err
	}
	var text strings.Builder
	p := protocol.ReportParams{ID: id}
	for {
		page, err := s.core.ReportRead(context.Background(), p, true)
		if err != nil {
			return "", err
		}
		if text.Len()+len(page.Text) > 8<<20 {
			return "", protocol.Fail("QUOTA_EXCEEDED", "排障包超过保存上限")
		}
		text.WriteString(page.Text)
		if !page.HasMore {
			break
		}
		p.After = page.NextAfter
	}
	// Save only after all pages have passed current authorization/revision checks.
	f, err := os.CreateTemp(filepath.Dir(name), ".wingsh-report-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err = io.WriteString(f, text.String()); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = os.Rename(f.Name(), name); err != nil {
		return "", err
	}
	return name, nil
}
