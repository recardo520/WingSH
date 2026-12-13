package desktop

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"wingsh/internal/protocol"
	"wingsh/internal/update"
)

// Populated together by tools/build. Source builds are offline by default.
var updateRepository, updatePublicKey string

type UpdateInfo struct {
	Version  string         `json:"version"`
	Notes    string         `json:"notes"`
	Packages []update.Asset `json:"packages"`
	Damaged  bool           `json:"damaged"`
	Ready    string         `json:"ready"`
}

type updater struct {
	mu      sync.Mutex
	client  *update.Client
	cancel  context.CancelFunc
	stopped bool
	info    UpdateInfo
	pending string
}

func (u *updater) configure(dir string) {
	client, err := update.New(updateRepository, updatePublicKey, protocol.AppVersion, filepath.Join(dir, "updates"))
	if err != nil {
		log.Printf("Updates disabled: %v", err)
		return
	}
	u.client = client
}

func StopUpdates(s *Service) { s.updates.stop() }

// A non-nil cancel grants one operation exclusive use of info, without
// holding the mutex during network or disk I/O. Shutdown can still cancel it.
func (u *updater) begin(ctx context.Context) (context.Context, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.client == nil {
		return nil, errors.New("UPDATE_UNCONFIGURED")
	}
	if u.stopped || u.cancel != nil || u.pending != "" {
		return nil, errors.New("UPDATE_BUSY")
	}
	ctx, u.cancel = context.WithCancel(ctx)
	return ctx, nil
}

func (u *updater) end() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.cancel()
	u.cancel = nil
}

func (u *updater) stop() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.stopped = true
	if u.cancel != nil {
		u.cancel()
	}
}

func (s *Service) CheckForUpdate(ctx context.Context, cached bool) (UpdateInfo, error) {
	u := &s.updates
	ctx, err := u.begin(ctx)
	if err != nil {
		return UpdateInfo{}, err
	}
	defer u.end()
	u.info = UpdateInfo{}
	m, err := u.client.Check(ctx, cached)
	if err != nil {
		if cached && errors.Is(err, os.ErrNotExist) {
			return UpdateInfo{}, errors.New("UPDATE_NO_CACHE")
		}
		return UpdateInfo{}, updateError(err)
	}
	info := UpdateInfo{Version: m.Version, Notes: m.Notes, Packages: m.Assets}
	for _, a := range info.Packages {
		if _, err := u.client.VerifiedPath(a); err == nil {
			info.Ready = a.Name
			break
		} else if errors.Is(err, update.ErrInvalid) {
			info.Damaged = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return UpdateInfo{}, updateError(err)
		}
	}
	u.info = info
	return info, nil
}

func updateError(err error) error {
	switch {
	case errors.Is(err, update.ErrInvalid):
		return errors.New("UPDATE_INVALID")
	case errors.Is(err, context.Canceled):
		return errors.New("UPDATE_CANCELLED")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("UPDATE_TIMEOUT")
	}
	var fileErr *os.PathError
	if errors.As(err, &fileErr) {
		return errors.New("UPDATE_STORAGE")
	}
	return errors.New("UPDATE_FETCH: " + err.Error())
}

func (u *updater) selected(name string) (update.Asset, error) {
	for _, a := range u.info.Packages {
		if a.Name == name {
			return a, nil
		}
	}
	return update.Asset{}, errors.New("UPDATE_STALE")
}

func (s *Service) DownloadUpdate(ctx context.Context, name string) error {
	u := &s.updates
	ctx, err := u.begin(ctx)
	if err != nil {
		return err
	}
	defer u.end()
	a, err := u.selected(name)
	if err != nil {
		return err
	}
	err = u.client.Download(ctx, u.info.Version, a, func(n int64) {
		if app := application.Get(); app != nil {
			app.Event.Emit("wingsh:update:progress", n)
		}
	})
	if err != nil {
		return updateError(err)
	}
	u.info.Ready = name
	return nil
}

func (s *Service) InstallUpdate(name string) error {
	u := &s.updates
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.client == nil {
		return errors.New("UPDATE_UNCONFIGURED")
	}
	if u.stopped || u.cancel != nil || u.pending != "" {
		return errors.New("UPDATE_BUSY")
	}
	if name == "" || name != u.info.Ready {
		return errors.New("UPDATE_STALE")
	}
	s.mu.Lock()
	uninstalling := s.uninstalling
	s.mu.Unlock()
	if uninstalling || s.core == nil {
		return errors.New("UPDATE_BUSY")
	}
	if s.core.ActiveCount() != 0 {
		return errors.New("UPDATE_ACTIVE")
	}
	app := application.Get()
	if app == nil {
		return errors.New("UPDATE_UNCONFIGURED")
	}
	u.pending = name
	// Quit may synchronously drain the binding that requested it.
	go app.Quit()
	return nil
}

// Invoked only by the native quit hook, never by AI IPC. Re-hash the file
// after the confirmation, even if it was previously verified in this session.
func BeginPendingUpdate(s *Service) error {
	u := &s.updates
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.pending == "" {
		return nil
	}
	a, err := u.selected(u.pending)
	u.pending = ""
	if err != nil {
		return err
	}
	path, err := u.client.VerifiedPath(a)
	if err != nil {
		u.info.Ready = ""
		return updateError(errors.Join(update.ErrInvalid, err))
	}
	if s.core.ActiveCount() != 0 {
		return errors.New("UPDATE_ACTIVE")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("/usr/bin/open", path)
	case "windows":
		cmd = exec.Command(path, "/WAITPID="+strconv.Itoa(os.Getpid()))
	case "linux":
		// AppImages are portable executables, not installers. Show the verified
		// file rather than starting another instance with access to the database.
		if strings.HasSuffix(path, ".AppImage") {
			path = filepath.Dir(path)
		}
		cmd = exec.Command("xdg-open", path)
	default:
		return errors.New("unsupported platform")
	}
	if runtime.GOOS == "darwin" {
		err = cmd.Run()
	} else if err = cmd.Start(); err == nil {
		err = cmd.Process.Release()
	}
	if err == nil {
		u.stopped = true
	}
	return err
}
