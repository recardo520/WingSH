package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	iconassets "wingsh/assets/icon"
	"wingsh/frontend"
	"wingsh/internal/core"
	"wingsh/internal/credential"
	"wingsh/internal/desktop"
	"wingsh/internal/ipc"
	"wingsh/internal/platform"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

type startupRPC struct {
	core     atomic.Pointer[core.Core]
	activate chan struct{}
}

func (s *startupRPC) RPC(ctx context.Context, req protocol.Request) protocol.Response {
	if req.Method == "app.activate" && strings.Split(req.ProtocolVersion, ".")[0] == "1" && req.RequestID != "" {
		select {
		case s.activate <- struct{}{}:
		default:
		}
		return protocol.Response{ProtocolVersion: protocol.Version, RequestID: req.RequestID, OK: true}
	}
	if c := s.core.Load(); c != nil {
		return c.RPC(ctx, req)
	}
	return protocol.Response{ProtocolVersion: protocol.Version, RequestID: req.RequestID, Error: protocol.Fail("RESOURCE_BUSY", "桌面核心正在初始化")}
}

// The lock must remain reachable even if a stuck worker prevents clean shutdown
// and the platform displays a blocking error dialog before process exit.
type desktopLifetime struct {
	server    *ipc.Server
	db        *store.Store
	core      *core.Core
	service   *desktop.Service
	stopping  atomic.Bool
	drained   atomic.Bool
	drainOnce sync.Once
	err       error
}

// WebKit needs the main thread to finish in-flight binding responses. Veto the
// first quit and ask again only after those requests have released their pins.
func (l *desktopLifetime) beginQuit(quit func()) {
	if !l.stopping.CompareAndSwap(false, true) {
		return
	}
	go func() {
		l.drain()
		l.drained.Store(true)
		quit()
	}()
}

func (l *desktopLifetime) drain() {
	l.drainOnce.Do(func() {
		l.stopping.Store(true)
		if l.service != nil {
			desktop.StopUpdates(l.service)
		}
		stopErr := l.server.Stop()
		if l.core != nil {
			l.err = l.core.Close()
			if errors.Is(l.err, core.ErrShutdownTimeout) {
				l.err = errors.Join(stopErr, l.err)
				return
			}
		}
		if l.db != nil {
			l.err = errors.Join(l.err, l.db.Close())
		}
	})
}

func (l *desktopLifetime) shutdown() error {
	l.drain() // Also covers startup failures before the native quit hook runs.
	if errors.Is(l.err, core.ErrShutdownTimeout) {
		return l.err
	}
	// Keep the instance lock until native shutdown. Close includes the Stop error.
	return errors.Join(l.err, l.server.Close())
}

func main() {
	var life desktopLifetime
	if err := run(&life); err != nil {
		fmt.Fprintln(os.Stderr, "WingSH:", err)
		if alertErr := platform.StartupError(err.Error()); alertErr != nil {
			log.Print("显示启动错误失败: ", alertErr)
		}
		runtime.KeepAlive(&life)
		os.Exit(1)
	}
}
func run(life *desktopLifetime) (runErr error) {
	custom := flag.String("data-dir", "", "独立数据目录")
	flag.Parse()
	dir := *custom
	var err error
	if dir == "" {
		dir, err = ipc.DataDir()
		if err != nil {
			return err
		}
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	handler := &startupRPC{activate: make(chan struct{}, 1)}
	server, err := ipc.Start(dir, handler)
	if err != nil {
		if errors.Is(err, ipc.ErrAlreadyRunning) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			response := ipc.Call(ctx, dir, protocol.Request{ProtocolVersion: protocol.Version, RequestID: protocol.ID("activate"), Caller: "desktop", Method: "app.activate"})
			if response.OK {
				return nil
			}
			return fmt.Errorf("已有实例，但激活窗口失败: %w", response.Error)
		}
		return err
	}
	life.server = server
	defer func() { runErr = errors.Join(runErr, life.shutdown()) }()
	key, err := credential.LoadOrCreateLocalKey(dir)
	if err != nil {
		return err
	}
	aead, err := credential.Cipher(key)
	clear(key)
	if err != nil {
		return err
	}
	db, err := store.Open(dir, aead)
	if err != nil {
		return err
	}
	life.db = db
	c, err := core.New(db, func(title, body string) {
		if life.service != nil {
			desktop.Notify(life.service, title, body)
		}
	}, platform.SleepGuard())
	if err != nil {
		return err
	}
	life.core = c
	service := desktop.New(c)
	life.service = service
	handler.core.Store(c)
	assets, err := fs.Sub(frontend.Assets, "dist")
	if err != nil {
		return err
	}
	var app *application.App
	var quitConfirmed, quitPrompt atomic.Bool
	app = application.New(application.Options{Name: "WingSH", Description: "SSH tasks with human approval", Icon: iconassets.AppIconPNG, Services: []application.Service{application.NewService(service)}, Assets: application.AssetOptions{Handler: application.BundledAssetFileServer(assets), Middleware: func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// xterm.js v6 DOM renderer injects dynamic <style> sheets for cell dimensions,
			// ANSI colors, cursor, and search highlights; script-src and all network directives stay strict.
			w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-src 'none'; form-action 'none'")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			// The bundled Wails HTTP transport executes bindings synchronously here.
			if r.URL.Path == "/wails/runtime" {
				if life.stopping.Load() {
					http.Error(w, "application shutting down", http.StatusServiceUnavailable)
					return
				}
				done, ok := c.BeginRequest()
				if !ok {
					http.Error(w, "application shutting down", http.StatusServiceUnavailable)
					return
				}
				defer done()
			}
			next.ServeHTTP(w, r)
		})
	}}, ShouldQuit: func() bool {
		if life.stopping.Load() {
			return life.drained.Load()
		}
		if err := desktop.BeginPendingUpdate(service); err != nil {
			go func() {
				title, confirm := "无法开始更新", "知道了"
				msg := "请重新检查更新，并确认安装包可以打开。"
				if err.Error() == "UPDATE_ACTIVE" {
					msg = "请先关闭终端，等待传输和任务结束。"
				}
				if service.Language() == "en" {
					title, confirm = "Could Not Start Update", "OK"
					msg = "Check for updates again and make sure the installer can be opened."
					if err.Error() == "UPDATE_ACTIVE" {
						msg = "Close terminals and wait for transfers and jobs to finish first."
					}
				}
				dialog := app.Dialog.Question().SetTitle(title).SetMessage(msg + "\n" + err.Error())
				dialog.AddButton(confirm).SetAsDefault().SetAsCancel().OnClick(func() {})
				dialog.Show()
			}()
			return false
		}
		if quitConfirmed.Load() || c.ActiveCount() == 0 {
			if err := desktop.BeginPendingUninstall(service, os.Getpid()); err != nil {
				quitConfirmed.Store(false)
				quitPrompt.Store(false)
				go func() {
					title, confirm := "卸载程序无法启动", "知道了"
					if service.Language() == "en" {
						title, confirm = "Could Not Start Uninstaller", "OK"
					}
					dialog := app.Dialog.Question().SetTitle(title).SetMessage(err.Error())
					dialog.AddButton(confirm).SetAsDefault().SetAsCancel().OnClick(func() {})
					dialog.Show()
				}()
				return false
			}
			life.beginQuit(app.Quit)
			return false
		}
		if !quitPrompt.CompareAndSwap(false, true) {
			return false
		}
		go func() {
			if service.Language() == "en" {
				dialog := app.Dialog.Question().
					SetTitle("Quit WingSH?").
					SetMessage("There are active terminals, file transfers, or running jobs. Quitting will close terminals, cancel transfers, and request running jobs to stop; jobs without remote cleanup confirmation will remain marked unknown.")
				dialog.AddButton("Keep Running").SetAsDefault().SetAsCancel().OnClick(func() {
					desktop.CancelPendingUninstall(service)
					quitPrompt.Store(false)
				})
				dialog.AddButton("Stop Tasks & Quit").OnClick(func() { quitConfirmed.Store(true); app.Quit() })
				dialog.Show()
			} else {
				dialog := app.Dialog.Question().SetTitle("退出 WingSH？").SetMessage("仍有活动终端、文件传输或未结束的任务。退出将关闭终端、中止文件传输并请求停止任务；未取得远端清理证据时状态会保留为未知。")
				dialog.AddButton("继续运行").SetAsDefault().SetAsCancel().OnClick(func() {
					desktop.CancelPendingUninstall(service)
					quitPrompt.Store(false)
				})
				dialog.AddButton("停止任务并退出").OnClick(func() { quitConfirmed.Store(true); app.Quit() })
				dialog.Show()
			}
		}()
		return false
	}, Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false}, OnShutdown: func() {
		shutdownErr := life.shutdown()
		if shutdownErr != nil {
			log.Print(shutdownErr)
		}
		if err := desktop.FinishPendingUpdate(service, shutdownErr); err != nil {
			log.Print(err)
			msg := "未能完成更新，请重新打开 WingSH。"
			if service.Language() == "en" {
				msg = "The update could not be completed. Please reopen WingSH."
			}
			if alertErr := platform.StartupError(msg + "\n" + err.Error()); alertErr != nil {
				log.Print(alertErr)
			}
		}
	}})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:           "WingSH",
		Width:           1280,
		Height:          840,
		MinWidth:        860,
		MinHeight:       600,
		URL:             "/",
		DevToolsEnabled: false,
		EnableFileDrop:  true,
		Mac: application.MacWindow{
			DisableEscapeExitsFullscreen: true,
			TitleBar: application.MacTitleBar{
				AppearsTransparent: true,
				HideTitle:          true,
				FullSizeContent:    true,
			},
		},
	})
	window.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		ctx := e.Context()
		desktop.HandleWindowFilesDropped(service, window.Name(), ctx.DroppedFiles(), ctx.DropTargetDetails())
	})
	activationDone := make(chan struct{})
	defer close(activationDone)
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			for {
				select {
				case <-handler.activate:
					window.Show()
					window.Focus()
				case <-activationDone:
					return
				}
			}
		}()
	})
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		e.Cancel()
		if platform.CanHideWindow() {
			window.Hide()
		} else {
			// Quit uses the same active-task confirmation as the tray menu.
			app.Quit()
		}
	})
	tray := app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(iconassets.TrayTemplatePNG)
	} else {
		tray.SetIcon(iconassets.AppIconPNG)
	}
	tray.SetTooltip("WingSH")
	buildTrayMenu := func(lang string) {
		menu := app.NewMenu()
		if lang == "en" {
			menu.Add("Open WingSH").OnClick(func(*application.Context) { window.Show(); window.Focus() })
			menu.AddSeparator()
			menu.Add("Quit & Stop Active Tasks").OnClick(func(*application.Context) { app.Quit() })
		} else {
			menu.Add("打开 WingSH").OnClick(func(*application.Context) { window.Show(); window.Focus() })
			menu.AddSeparator()
			menu.Add("退出并停止活动任务").OnClick(func(*application.Context) { app.Quit() })
		}
		tray.SetMenu(menu)
	}
	tray.OnClick(func() { window.Show(); window.Focus() })
	desktop.SetWindowCallbacks(service, func() { window.Show(); window.Focus() }, func(n int) {
		if runtime.GOOS == "darwin" {
			if n > 0 {
				tray.SetLabel(fmt.Sprint(n))
			} else {
				tray.SetLabel("")
			}
		}
		if service.Language() == "en" {
			if n > 0 {
				tray.SetTooltip(fmt.Sprintf("WingSH · %d pending approvals", n))
			} else {
				tray.SetTooltip("WingSH")
			}
		} else {
			tray.SetTooltip(fmt.Sprintf("WingSH · %d 个待审批", n))
		}
	})
	desktop.SetLanguageCallback(service, buildTrayMenu)
	return app.Run()
}
