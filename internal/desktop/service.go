package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"wingsh/internal/core"
	"wingsh/internal/privacymodel"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

// Only these concrete management operations are bound to the local WebView.
// The AI IPC dispatcher cannot select this service or escalate via a flag.
type Service struct {
	onboardingMu sync.Mutex
	updates      updater
	core         *core.Core
	notify       *notifications.NotificationService
	mu           sync.Mutex
	// Serialize language changes and native callbacks independently of mu: callbacks
	// may read Language(), which takes mu itself.
	languageMu       sync.Mutex
	lang             string
	onLangChange     func(string)
	lastPending      int
	notice           string
	cliSyncError     string
	show             func()
	badge            func(int)
	watchCancel      context.CancelFunc
	watchDone        chan struct{}
	sftpDrops        map[string]*frozenSFTPDrop
	dropSink         func(protocol.SFTPDropBatch)
	uninstallPath    string
	uninstalling     bool
	uninstallStarted bool
}

func New(c *core.Core) *Service {
	s := &Service{core: c, lang: detectSystemLanguage()}
	if c != nil && (updateRepository != "" || updatePublicKey != "") {
		s.updates.configure(c.DataDirectory())
	}
	return s
}
func SetWindowCallbacks(s *Service, show func(), badge func(int)) { s.show = show; s.badge = badge }
func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.syncInstalledCLI()
	watchCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.mu.Lock()
	s.watchCancel = cancel
	s.watchDone = done
	s.mu.Unlock()
	go s.watchChanges(watchCtx, done)
	if s.core != nil {
		s.core.SetSFTPTransferSink(func(evt protocol.SFTPTransferEvent) {
			if app := application.Get(); app != nil {
				app.Event.Emit("wingsh:sftp:transfer", evt)
			}
		})
	}

	n := notifications.New()
	if err := n.ServiceStartup(ctx, application.ServiceOptions{}); err != nil {
		s.mu.Lock()
		s.notice = "系统通知不可用: " + err.Error()
		s.mu.Unlock()
		return nil
	}
	n.OnNotificationResponse(func(result notifications.NotificationResult) {
		if result.Error == nil && s.show != nil {
			s.show()
		}
	})
	s.mu.Lock()
	s.notify = n
	s.mu.Unlock()
	return nil
}
func (s *Service) watchChanges(ctx context.Context, done chan struct{}) {
	defer close(done)
	if s.core == nil {
		return
	}
	// Advertise the last published batch even if there is no next event to
	// expose a gap. A checkpoint neither drains Core nor creates a new sequence.
	checkpoint := time.NewTicker(5 * time.Second)
	defer checkpoint.Stop()
	var published uint64
	for {
		ch := s.core.DesktopReady()
		select {
		case <-ctx.Done():
			return
		case <-checkpoint.C:
			if app := application.Get(); app != nil {
				app.Event.Emit("wingsh:checkpoint", published)
			}
			continue
		case <-ch:
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		changes := s.core.TakeDesktopChanges()
		published = changes.Seq
		if app := application.Get(); app != nil {
			app.Event.Emit("wingsh:changed", changes)
		}
	}
}
func (s *Service) ServiceShutdown() error {
	s.updates.stop()
	if s.core != nil {
		s.core.SetSFTPTransferSink(nil)
	}
	s.mu.Lock()
	cancel := s.watchCancel
	done := s.watchDone
	n := s.notify
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	if n != nil {
		return n.ServiceShutdown()
	}
	return nil
}
func Notify(s *Service, title, body string) {
	s.mu.Lock()
	n := s.notify
	en := s.lang == "en"
	s.mu.Unlock()
	if n != nil {
		title, body = localizeNotification(en, title, body)
		if err := n.SendNotification(notifications.NotificationOptions{ID: protocol.ID("approval"), Title: title, Body: body}); err != nil {
			s.mu.Lock()
			s.notice = "审批通知未送达，请在应用内查看: " + err.Error()
			s.mu.Unlock()
			// The notification can fail after the corresponding job event.
			if app := application.Get(); app != nil {
				app.Event.Emit("wingsh:changed")
			}
		}
	}
}
func (s *Service) EnableNotifications() (bool, error) {
	if s.notify == nil {
		return false, protocol.Fail("CAPABILITY_UNSUPPORTED", "系统通知不可用，请使用打包后的应用")
	}
	return s.notify.RequestNotificationAuthorization()
}
func (s *Service) EditProxy(id, version string) (core.ProxyInput, error) {
	return s.core.EditProxy(id, version)
}
func (s *Service) InspectProxy(input core.ProxyInput, address string, port int, user string) (core.ProxyReview, error) {
	return s.core.InspectProxy(input, address, port, user)
}
func (s *Service) SaveHost(in core.HostInput) (protocol.Host, error) { return s.core.SaveHost(in) }
func (s *Service) AppPrivacy() store.AppPrivacy                      { return s.core.AppPrivacy() }
func (s *Service) SaveAppPrivacy(in store.AppPrivacy) (store.AppPrivacy, error) {
	return s.core.SaveAppPrivacy(in)
}
func (s *Service) PreviewPrivacy(in redact.Config, sample string) (string, error) {
	return s.core.PreviewPrivacy(in, sample)
}
func (s *Service) DeleteHost(id string) error { return s.core.DeleteHost(id) }
func (s *Service) Jobs(p protocol.ListParams) (protocol.Page[protocol.Job], error) {
	return s.core.DesktopJobs(p)
}
func (s *Service) ChangeHistory(id string, archived, purge bool) error {
	return s.core.ChangeHistory(id, archived, purge)
}
func (s *Service) ResolveUnresolvedJob(id, note string) (protocol.Job, error) {
	return s.core.ResolveUnresolvedJob(id, note)
}
func (s *Service) ConnectionSummaries(host string) []core.ConnectionSummary {
	return s.core.ConnectionSummaries(host)
}
func (s *Service) SetApprovalGrant(host string, minutes int) (core.ApprovalGrant, error) {
	return s.core.SetApprovalGrant(host, minutes)
}
func (s *Service) SetInspectionGrant(host string, capabilities []string, minutes int) (core.ApprovalGrant, error) {
	return s.core.SetInspectionGrant(host, capabilities, minutes)
}
func (s *Service) RevokeApprovalGrant(host string) error { return s.core.RevokeApprovalGrant(host) }
func (s *Service) TerminalForget(id string) error        { return s.core.TerminalForget(id) }

func (s *Service) SaveWorkspace(in core.WorkspaceInput) (protocol.Workspace, error) {
	return s.core.SaveWorkspace(in)
}
func (s *Service) DeleteWorkspace(id string) error { return s.core.DeleteWorkspace(id) }

func (s *Service) RespondWorkspaceAccess(id, workspace string, allow bool) error {
	return s.core.RespondWorkspaceAccess(id, workspace, allow)
}
func (s *Service) RevokeWorkspaceAccess(workspace string) error {
	return s.core.RevokeWorkspaceAccess(workspace)
}

func (s *Service) PickDirectory(currentPath string) (string, error) {
	app := application.Get()
	if app == nil {
		return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "桌面目录选择窗口不可用")
	}
	dialog := app.Dialog.OpenFile().SetTitle(s.tr("选择项目目录", "Select Workspace Folder")).CanChooseFiles(false).CanChooseDirectories(true).ShowHiddenFiles(true)
	if filepath.IsAbs(currentPath) {
		if info, err := os.Stat(currentPath); err == nil && info.IsDir() {
			dialog.SetDirectory(currentPath)
		}
	}
	if win := app.Window.Current(); win != nil {
		dialog.AttachToWindow(win)
	}
	return dialog.PromptForSingleSelection()
}
func (s *Service) Connect(host, password string) (protocol.Connection, error) {
	if password != "" {
		if err := s.core.SetPassword(host, password); err != nil {
			return protocol.Connection{}, err
		}
	}
	return s.core.Reconnect(host)
}
func (s *Service) CloseConnection(id string) (protocol.Connection, error) {
	return s.core.CloseConnection(id, true)
}
func (s *Service) AcceptTrust(connection, fingerprint string) (protocol.Connection, error) {
	return s.core.AcceptTrust(connection, fingerprint)
}
func (s *Service) Job(id string) (protocol.Job, error) {
	return s.core.Job(context.Background(), protocol.ListParams{ID: id}, false, true)
}
func (s *Service) Details(id string) (core.Details, error) {
	return s.core.Details(id)
}
func (s *Service) Approve(id, digest string, approve bool) (protocol.Job, error) {
	return s.core.Approve(id, digest, approve)
}
func (s *Service) Cancel(id string) (protocol.Job, error) { return s.core.Cancel(id, true) }
func (s *Service) Output(id string, after uint64) (protocol.OutputPage, error) {
	return s.core.Output(protocol.ListParams{ID: id, After: after}, true)
}
func (s *Service) OutputLogPolicy() protocol.OutputLogPolicy { return s.core.OutputLogPolicy() }
func (s *Service) SaveOutputLogPolicy(p protocol.OutputLogPolicy) error {
	return s.core.SaveOutputLogPolicy(p)
}

func (s *Service) StoreAuthenticationSecret(host, secret string, remember bool) error {
	return s.core.StoreAuthenticationSecret(host, secret, remember)
}
func (s *Service) LoadAuthenticationSecret(host string) error {
	return s.core.LoadAuthenticationSecret(host)
}
func (s *Service) ForgetAuthenticationSecret(host string) error {
	return s.core.ForgetAuthenticationSecret(host)
}
func (s *Service) ForgetAuthenticationPrivateKey(host string) error {
	return s.core.ForgetAuthenticationPrivateKey(host)
}
func (s *Service) InspectPrivateKeyFile(path string) (core.PrivateKeyInspection, error) {
	return s.core.InspectPrivateKeyFile(path)
}

func (s *Service) AnswerAuthentication(connection, challenge string, answers []string) error {
	return s.core.AnswerAuthentication(connection, challenge, answers)
}
func (s *Service) ListAgentKeys(socket string) ([]sshconn.AgentKey, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return sshconn.ListAgentKeys(ctx, socket)
}
func (s *Service) ImportKnownHost(host, filename, fingerprint string) (protocol.Host, error) {
	return s.core.ImportKnownHost(host, filename, fingerprint)
}

func (s *Service) TerminalOpen(p protocol.TerminalParams) (protocol.TerminalView, error) {
	return s.core.TerminalOpen(p, true)
}
func (s *Service) Terminals(p protocol.ListParams) (protocol.Page[protocol.TerminalView], error) {
	return s.core.TerminalList(p, true)
}
func (s *Service) TerminalRead(p protocol.TerminalParams) (protocol.TerminalRead, error) {
	return s.core.TerminalRead(context.Background(), p, true)
}
func (s *Service) TerminalWrite(p protocol.TerminalParams) error {
	return s.core.TerminalWrite(p, true)
}
func (s *Service) TerminalClose(id string) (protocol.TerminalView, error) {
	return s.core.TerminalClose(id, true)
}

func (s *Service) TerminalResize(id string, columns, rows int) error {
	return s.core.TerminalResize(id, columns, rows)
}
func (s *Service) ExpandTerminalConnection(host string) (protocol.Connection, error) {
	return s.core.ExpandTerminalConnection(host)
}

func (s *Service) PickSSHFile(purpose, currentPath string) (string, error) {
	var title string
	switch purpose {
	case "kube_ca":
		title = s.tr("选择 Kubernetes CA 证书", "Select Kubernetes CA certificate")
	case "kube_cert":
		title = s.tr("选择 Kubernetes 客户端证书", "Select Kubernetes client certificate")
	case "kube_key":
		title = s.tr("选择 Kubernetes 客户端私钥", "Select Kubernetes client private key")
	case "kube_token":
		title = s.tr("选择 Kubernetes Token 文件", "Select Kubernetes token file")
	case "kubeconfig":
		title = s.tr("选择 Kubeconfig", "Choose Kubeconfig")
	case "config":
		title = s.tr("选择 SSH 配置文件", "Select SSH Config File")
	case "secret_bundle":
		title = s.tr("选择 WingSH 项目保险库文件", "Select a WingSH Project Vault file")
	case "host_bundle":
		title = s.tr("选择 WingSH 主机文件", "Select WingSH Host Bundle")
	case "private_key":
		title = s.tr("选择 SSH 私钥文件", "Select SSH Private Key")
	case "known_hosts":
		title = s.tr("选择 known_hosts 文件", "Select known_hosts File")
	default:
		return "", protocol.Fail("INVALID_ARGUMENT", "不支持的文件选择类型")
	}
	app := application.Get()
	if app == nil {
		return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "桌面文件选择窗口不可用")
	}
	dir := ""
	if currentPath != "" && filepath.IsAbs(currentPath) {
		candidate := filepath.Dir(currentPath)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			dir = candidate
		}
	}
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			sshDir := filepath.Join(home, ".ssh")
			if purpose == "kubeconfig" || strings.HasPrefix(purpose, "kube_") {
				sshDir = filepath.Join(home, ".kube")
			}
			if info, statErr := os.Stat(sshDir); purpose != "host_bundle" && purpose != "secret_bundle" && statErr == nil && info.IsDir() {
				dir = sshDir
			} else {
				dir = home
			}
		}
	}
	dialog := app.Dialog.OpenFile().
		SetTitle(title).
		CanChooseFiles(true).
		CanChooseDirectories(false).
		ShowHiddenFiles(true)
	if purpose == "host_bundle" || purpose == "secret_bundle" {
		dialog.AddFilter("WingSH", "*.wingsh")
	}
	if dir != "" {
		dialog.SetDirectory(dir)
	}
	if win := app.Window.Current(); win != nil {
		dialog.AttachToWindow(win)
	}
	return dialog.PromptForSingleSelection()
}

func (s *Service) PrivacyModelStatus() privacymodel.Status { return s.core.PrivacyModelStatus() }
func (s *Service) InstallPrivacyModel() (privacymodel.Status, error) {
	return s.core.InstallPrivacyModel()
}

func (s *Service) TerminalHistory(p protocol.ListParams) (protocol.Page[protocol.TerminalSession], error) {
	return s.core.TerminalHistory(p)
}
func (s *Service) TerminalHistoryRead(id string, after uint64, tail bool) (protocol.TerminalHistoryPage, error) {
	return s.core.TerminalHistoryRead(id, after, tail)
}
func (s *Service) PurgeTerminalHistory(id string) error { return s.core.PurgeTerminalHistory(id) }

func (s *Service) FileRead(p protocol.FileParams) (protocol.FilePage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), protocol.PrivacyReadTimeout)
	defer cancel()
	return s.core.FileRead(ctx, p, true)
}
func (s *Service) FileCreate(p protocol.FileParams) (protocol.Job, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return s.core.FileCreate(ctx, p, "desktop", true)
}
func (s *Service) FileRollback(p protocol.FileParams) (protocol.Job, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return s.core.FileRollback(ctx, p, "desktop", true)
}
func (s *Service) DeleteFileBackup(id string) error { return s.core.DeleteFileBackup(id) }

func (s *Service) Pulse(ctx context.Context, p protocol.PulseParams) (protocol.Pulse, error) {
	return s.core.Pulse(ctx, p, true)
}

func (s *Service) SSHImportPreview(path string) (core.SSHImportPreview, error) {
	return s.core.SSHImportPreview(path)
}
func (s *Service) SSHImportApply(path, digest string, aliases []string) ([]core.SSHImportResult, error) {
	return s.core.SSHImportApply(path, digest, aliases)
}
func (s *Service) DiscoverAgents() ([]sshconn.AgentSocket, error) { return sshconn.DiscoverAgents() }

func (s *Service) FileBackups(q store.FileBackupQuery) (store.FileBackupPage, error) {
	return s.core.FileBackups(q)
}
func (s *Service) FileBackupUsage() (store.FileBackupUsage, error) {
	return s.core.FileBackupUsage()
}
func (s *Service) Inspect(p protocol.StartParams) (protocol.Job, error) {
	if p.Inspection == nil {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "必须指定结构化巡检能力")
	}
	return s.core.Start(p, "desktop")
}

// Privacy inspection and original-value reveal are desktop-only bindings.
func (s *Service) PrivacyStats(window string) (core.PrivacyDashboard, error) {
	return s.core.PrivacyStats(window)
}
func (s *Service) ClearPrivacyStats() error { return s.core.ClearPrivacyStats() }
func (s *Service) PrivacyMappings(q core.PrivacyMappingQuery) (core.PrivacyMappingPage, error) {
	return s.core.PrivacyMappings(q)
}
func (s *Service) RevealPrivacyMapping(alias string) (core.PrivacyMappingReveal, error) {
	return s.core.RevealPrivacyMapping(alias)
}

func (s *Service) FileBackupIDs(q store.FileBackupQuery) ([]string, error) {
	return s.core.FileBackupIDs(q)
}

func (s *Service) PreviewKube(src protocol.KubeSource) (protocol.KubePreview, error) {
	return s.core.PreviewKube(src)
}
func (s *Service) ImportKube(src protocol.KubeSource, digest string, b protocol.KubeBinding) (protocol.KubeBinding, error) {
	return s.core.ImportKube(src, digest, b)
}
func (s *Service) KubeBindings(workspace string) ([]protocol.KubeBinding, error) {
	return s.core.KubeBindings(workspace)
}
func (s *Service) RemoveKube(workspace, id string) error { return s.core.RemoveKube(workspace, id) }
func (s *Service) ReadKube(q protocol.KubeQuery) (protocol.KubeResult, error) {
	return s.core.ReadKube(q)
}
func (s *Service) RespondKube(id string, allow bool) error { return s.core.RespondKube(id, allow) }

func (s *Service) OpenKubeStream(q protocol.KubeQuery) (protocol.KubeStream, error) {
	return s.core.OpenKubeStream(q)
}
func (s *Service) KubeStreams(workspace, cluster string) []protocol.KubeStream {
	return s.core.KubeStreams(workspace, cluster)
}
func (s *Service) KubeStreamAction(p protocol.KubeStreamRequest) (protocol.KubeStream, error) {
	return s.core.KubeStreamAction(p)
}
func (s *Service) PreviewKubeScale(p protocol.KubeScaleRequest, revision string) error {
	return s.core.PreviewKubeScale(p, revision)
}
func (s *Service) ScaleKube(p protocol.KubeScaleRequest, revision string) (protocol.KubeScale, error) {
	return s.core.ScaleKube(p, revision)
}
