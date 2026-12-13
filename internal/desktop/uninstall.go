package desktop

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func (s *Service) RequestUninstall() error {
	if runtime.GOOS != "windows" {
		return errors.New("application uninstall is available only on Windows")
	}
	app := application.Get()
	if app == nil {
		return errors.New("desktop application is not running")
	}
	s.updates.mu.Lock()
	if s.updates.pending != "" || s.updates.stopped {
		s.updates.mu.Unlock()
		return errors.New("update is already in progress")
	}
	s.mu.Lock()
	s.updates.mu.Unlock()
	if s.uninstalling {
		s.mu.Unlock()
		return errors.New("uninstall is already in progress")
	}
	path, err := windowsUninstallerPath()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	s.uninstallPath = path
	s.uninstalling = true
	s.mu.Unlock()
	app.Quit()
	return nil
}

func BeginPendingUninstall(s *Service, parentPID int) error {
	s.mu.Lock()
	if !s.uninstalling || s.uninstallStarted {
		s.mu.Unlock()
		return nil
	}
	path := s.uninstallPath
	s.uninstallStarted = true
	s.mu.Unlock()
	if path == "" {
		s.mu.Lock()
		s.uninstalling = false
		s.uninstallStarted = false
		s.mu.Unlock()
		return errors.New("WingSH uninstall path is missing")
	}
	if err := launchWindowsUninstaller(path, parentPID); err != nil {
		s.mu.Lock()
		s.uninstallPath = ""
		s.uninstalling = false
		s.uninstallStarted = false
		s.mu.Unlock()
		return fmt.Errorf("start Windows uninstaller: %w", err)
	}
	return nil
}

func CancelPendingUninstall(s *Service) {
	s.mu.Lock()
	s.uninstallPath = ""
	s.uninstalling = false
	s.uninstallStarted = false
	s.mu.Unlock()
}
