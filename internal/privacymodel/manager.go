// Package privacymodel installs a pinned, optional local inference worker.
// Constructing a Manager neither downloads files nor starts a process.
package privacymodel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

//go:embed manifest.json.gz
var manifestBytes []byte

// WorkerSHA is injected after building/signing the adjacent native worker.
// A modified helper must never execute with plaintext model inputs.
var WorkerSHA string

type asset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Path   string `json:"path"`
	Kind   string `json:"kind"`
}
type installedFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Link   string `json:"link,omitempty"`
}
type platform struct {
	Assets []asset         `json:"assets"`
	Files  []installedFile `json:"files"`
}
type manifest struct {
	Version   string              `json:"version"`
	Commit    string              `json:"commit"`
	Platforms map[string]platform `json:"platforms"`
}

type Status struct {
	State           string `json:"state"`
	Version         string `json:"version"`
	DownloadBytes   int64  `json:"download_bytes"`
	InstalledBytes  int64  `json:"installed_bytes"`
	DownloadedBytes int64  `json:"downloaded_bytes"`
	Error           string `json:"error,omitempty"`
	Detail          string `json:"detail,omitempty"`
	Backend         string `json:"backend,omitempty"`
	BackendDetail   string `json:"backend_detail,omitempty"`
	CacheBytes      int64  `json:"cache_bytes"`
}
type process struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Scanner
	done   chan struct{}
}
type healthCheck struct {
	done chan struct{}
	err  error
}

type Manager struct {
	ctx                              context.Context
	cancel                           context.CancelFunc
	mu                               sync.Mutex
	status                           Status
	plan                             platform
	dir, version                     string
	workerPath, workerHash, cacheDir string
	workerSource                     string
	client                           *http.Client
	gate                             chan struct{}
	admission                        chan struct{}
	processMu                        sync.Mutex
	worker                           *process
	installing                       bool
	closed                           bool
	workers                          sync.WaitGroup
	timeout                          time.Duration
	startupTimeout                   time.Duration
	inferenceBudget                  time.Duration
	behindUntil                      time.Time
	check                            *healthCheck
	detectionMu                      sync.Mutex
	detections                       map[[32]byte]*detectionEntry
	detectionClock                   uint64
	detectionBytes                   int
}

var lockOnce sync.Once
var locked manifest
var lockError error

func New(parent context.Context, dataDir string) (*Manager, error) {
	lockOnce.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(manifestBytes))
		if err != nil {
			lockError = err
			return
		}
		defer zr.Close()
		lockError = json.NewDecoder(zr).Decode(&locked)
	})
	if lockError != nil {
		return nil, lockError
	}

	sum := sha256.New()
	sum.Write(manifestBytes)
	sum.Write([]byte("native-worker-v1"))
	version := locked.Version + "-" + hex.EncodeToString(sum.Sum(nil))[:16]
	ctx, cancel := context.WithCancel(parent)
	m := &Manager{ctx: ctx, cancel: cancel, plan: locked.Platforms[runtime.GOOS+"-"+runtime.GOARCH], dir: filepath.Join(dataDir, "models", version), version: version, client: &http.Client{Timeout: 5 * time.Minute}, gate: make(chan struct{}, 1), admission: make(chan struct{}, 8), timeout: 10 * time.Second, startupTimeout: 45 * time.Second, inferenceBudget: 15 * time.Second, detections: make(map[[32]byte]*detectionEntry)}
	executable, err := os.Executable()
	if err != nil {
		cancel()
		return nil, err
	}
	name := "wingsh-privacy-worker"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	m.workerPath = filepath.Join(filepath.Dir(executable), name)
	m.workerHash = WorkerSHA
	m.cacheDir = filepath.Join(dataDir, "models", "native-cache", version)
	m.status = Status{State: "not_installed", Version: version}
	if len(m.plan.Assets) == 0 {
		m.status.State = "unsupported"
	}
	for _, a := range m.plan.Assets {
		m.status.DownloadBytes += a.Size
	}
	for _, f := range m.plan.Files {
		m.status.InstalledBytes += f.Size
	}
	if digest, err := hex.DecodeString(m.workerHash); err == nil && len(digest) == sha256.Size {
		m.workerSource = m.workerPath
		m.workerPath = filepath.Join(dataDir, "models", "native-workers", m.workerHash, name)
		// Pin before the first request: an app rebuild can replace the bundled
		// helper even while this desktop process has never loaded its model.
		if err := m.prepareWorker(); err != nil {
			m.status.State = "error"
			m.status.Error = err.Error()
		}
	}
	return m, nil
}
func (m *Manager) Version() string { return m.version }
func unavailable() error {
	return protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "本地隐私模型未就绪或检测失败；请在桌面修复模型或切回 rules")
}
func modelFailure(reason, message string) *protocol.Error {
	err := protocol.Fail("REDACTION_MODEL_UNAVAILABLE", message)
	err.Details["reason"] = reason
	return err
}
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.status
	if s.State == "not_installed" {
		if _, err := os.Stat(m.dir); err == nil {
			s.State = "installed"
		}
	}
	return s
}
func (m *Manager) StartInstall() (Status, error) {
	m.mu.Lock()
	if m.closed || m.ctx.Err() != nil {
		m.mu.Unlock()
		return m.Status(), unavailable()
	}
	if len(m.plan.Assets) == 0 {
		m.mu.Unlock()
		return m.Status(), protocol.Fail("UNSUPPORTED", "当前平台尚无已锁定的隐私模型运行组件")
	}
	if m.installing {
		s := m.status
		m.mu.Unlock()
		return s, nil
	}
	m.installing = true
	m.status.State = "downloading"
	m.status.Error = ""
	m.status.Detail = ""
	m.status.DownloadedBytes = 0
	m.workers.Add(1)
	s := m.status
	m.mu.Unlock()
	go func() {
		defer m.workers.Done()
		err := m.install()
		m.mu.Lock()
		m.installing = false
		if err != nil {
			m.status.State = "error"
			m.status.Error = "模型安装失败：" + err.Error() + "；已校验的下载文件会保留，重试可复用"
		} else {
			m.status.State = "ready"
			m.status.Error = ""
			m.status.Detail = ""
		}
		m.mu.Unlock()
	}()
	return s, nil
}
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.stop()
	m.workers.Wait()
}
func (m *Manager) stop() {
	m.processMu.Lock()
	p := m.worker
	m.worker = nil
	m.processMu.Unlock()
	if p != nil {
		p.input.Close()
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		<-p.done
	}
}
func (m *Manager) operation(ctx context.Context, text *string) ([]redact.Span, error) {
	select {
	case m.admission <- struct{}{}:
		defer func() { <-m.admission }()
	default:
		return nil, unavailable()
	}
	// Admission and queueing have their own short bound. A cold load gets a
	// separate budget; it must not consume the inference window.
	queued, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
	case <-queued.Done():
		return nil, unavailable()
	case <-m.ctx.Done():
		return nil, unavailable()
	}
	m.mu.Lock()
	blocked := m.closed || m.installing
	m.mu.Unlock()
	if blocked {
		return nil, unavailable()
	}
	m.processMu.Lock()
	cold := m.worker == nil
	m.processMu.Unlock()
	var spans []redact.Span
	var err error
	if cold {
		_, err = m.bounded(ctx, m.startupTimeout, func(ctx context.Context) ([]redact.Span, error) { return nil, m.launch(ctx) })
	}
	if err == nil {
		spans, err = m.bounded(ctx, m.timeout, func(ctx context.Context) ([]redact.Span, error) { return m.exchange(ctx, text) })
	}
	m.mu.Lock()
	if err != nil {
		m.status.State = "error"
		m.status.Error = "模型未就绪、超时或已退出；请检查安装，重试读取或修复模型"
		var failure *protocol.Error
		if errors.As(err, &failure) && failure.Code == "REDACTION_MODEL_UNAVAILABLE" {
			m.status.Error = failure.Message
		}
	} else {
		m.status.State = "ready"
		m.status.Error = ""
	}
	m.mu.Unlock()
	return spans, err
}

// A blocking stdio read cannot observe a context by itself. Kill and reap the
// worker before releasing its serial gate on timeout, cancellation or failure.
func (m *Manager) bounded(parent context.Context, budget time.Duration, fn func(context.Context) ([]redact.Span, error)) ([]redact.Span, error) {
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	type result struct {
		spans []redact.Span
		err   error
	}
	out := make(chan result, 1)
	go func() { spans, err := fn(ctx); out <- result{spans, err} }()
	var r result
	select {
	case r = <-out:
	case <-ctx.Done():
		cancel()
		m.stop()
		r = <-out
		r.err = unavailable()
	case <-m.ctx.Done():
		cancel()
		m.stop()
		r = <-out
		r.err = unavailable()
	}
	if ctx.Err() != nil || m.ctx.Err() != nil || r.err != nil {
		m.stop()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			failure := protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "本地隐私模型处理超时；本次读取未返回内容，请检查模型状态后重试原读取")
			failure.Details["reason"] = "timeout"
			return nil, failure
		}
		var failure *protocol.Error
		if errors.As(r.err, &failure) && failure.Code == "REDACTION_MODEL_UNAVAILABLE" {
			return nil, failure
		}
		return nil, unavailable()
	}
	return r.spans, nil
}

// Health checks share the manager lifetime, including a complete stdio round
// trip. Canceling one reader only stops its wait, never the shared worker.
func (m *Manager) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return unavailable()
	}
	check := m.check
	if check == nil {
		check = &healthCheck{done: make(chan struct{})}
		m.check = check
		m.workers.Add(1)
		go func() {
			defer m.workers.Done()
			_, err := m.operation(m.ctx, nil)
			m.mu.Lock()
			check.err = err
			m.check = nil
			close(check.done)
			m.mu.Unlock()
		}()
	}
	m.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-m.ctx.Done():
		return unavailable()
	case <-check.done:
		return check.err
	}
}
func (m *Manager) Detect(ctx context.Context, text string) ([]redact.Span, error) {
	r, err := m.DetectPartial(ctx, text)
	if err == nil && r.Partial {
		err = modelTimeout()
	}
	return r.Spans, err
}
func (m *Manager) launch(ctx context.Context) error {
	if err := m.verify(ctx, m.dir); err != nil {
		return modelFailure("model_verification_failed", "模型文件校验失败；请在桌面修复模型后重试原读取")
	}
	if err := m.prepareWorker(); err != nil {
		return err
	}
	cmd := exec.CommandContext(m.ctx, m.workerPath, "--model", filepath.Join(m.dir, "model"), "--cache", m.cacheDir)
	cmd.Dir = m.dir
	configureWorker(cmd)
	cmd.Env = []string{"LANG=C.UTF-8"}
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"))
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return modelFailure("worker_start_failed", "隐私模型组件通信初始化失败；请检查应用安装后重试原读取")
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return modelFailure("worker_start_failed", "隐私模型组件启动失败；请检查应用安装和执行权限后重试原读取")
	}
	cmd.Stderr = io.Discard
	p := &process{cmd: cmd, input: input, output: bufio.NewScanner(output), done: make(chan struct{})}
	p.output.Buffer(make([]byte, 4096), 4<<20)
	// Serialize publication with Close/timeout. A cancelled launch never survives.
	m.processMu.Lock()
	if ctx.Err() != nil || m.ctx.Err() != nil {
		m.processMu.Unlock()
		input.Close()
		return unavailable()
	}
	err = cmd.Start()
	if err == nil {
		m.worker = p
		go func() { _ = cmd.Wait(); close(p.done) }()
	}
	m.processMu.Unlock()
	if err != nil {
		input.Close()
		return modelFailure("worker_start_failed", "隐私模型组件启动失败；请检查应用安装和执行权限后重试原读取")
	}
	ready, err := readReply(p)
	if err != nil || !ready.Ready {
		return modelFailure("worker_not_ready", "隐私模型组件未能完成加载；请在桌面检查模型状态后重试原读取")
	}
	m.updateBackend(ready)
	return nil
}

func (m *Manager) verifyWorker() error {
	if len(m.workerHash) != 64 {
		return modelFailure("worker_digest_missing", "应用缺少隐私模型组件校验信息；请重新安装完整的 WingSH 应用")
	}
	stat, err := os.Lstat(m.workerPath)
	if err != nil {
		return modelFailure("worker_missing", "隐私模型组件无法读取；请修复应用安装后重试原读取")
	}
	if !stat.Mode().IsRegular() {
		return modelFailure("worker_integrity_mismatch", "隐私模型组件校验失败，已阻止启动；请修复应用安装后重试原读取")
	}
	f, err := os.Open(m.workerPath)
	if err != nil {
		return modelFailure("worker_unreadable", "隐私模型组件无法读取；请修复应用安装后重试原读取")
	}
	defer f.Close()
	digest, _, err := hashFile(f)
	if err != nil {
		return modelFailure("worker_unreadable", "隐私模型组件无法读取；请修复应用安装后重试原读取")
	}
	if digest != m.workerHash {
		return modelFailure("worker_integrity_mismatch", "隐私模型组件与当前应用版本不匹配，已阻止启动；请重新打开 WingSH 或修复应用安装")
	}
	return nil
}

func (m *Manager) updateBackend(r reply) {
	if r.Backend != "Go CPU" && r.Backend != "CoreML (automatic compute units)" {
		return
	}
	m.mu.Lock()
	changed := m.status.Backend != r.Backend || m.status.CacheBytes == 0
	m.status.Backend = r.Backend
	m.status.BackendDetail = r.BackendDetail
	m.mu.Unlock()
	if !changed {
		return
	}
	var size int64
	err := filepath.WalkDir(m.cacheDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			size += info.Size()
		}
		return nil
	})
	if err == nil || os.IsNotExist(err) {
		m.mu.Lock()
		m.status.CacheBytes = size
		m.mu.Unlock()
	} else {
		m.detail("编译缓存大小读取失败：" + err.Error())
	}
}

func (m *Manager) exchange(ctx context.Context, text *string) ([]redact.Span, error) {
	if ctx.Err() != nil || m.ctx.Err() != nil {
		return nil, unavailable()
	}
	m.processMu.Lock()
	p := m.worker
	m.processMu.Unlock()
	if p == nil {
		return nil, unavailable()
	}
	select {
	case <-p.done:
		return nil, unavailable()
	default:
	}

	req := map[string]any{"ping": true}
	if text != nil {
		req = map[string]any{"text": *text}
	}
	if err := json.NewEncoder(p.input).Encode(req); err != nil {
		return nil, err
	}
	reply, err := readReply(p)
	if err != nil || reply.Error != "" {
		return nil, unavailable()
	}
	m.updateBackend(reply)
	if (text == nil && !reply.Ready) || (text != nil && reply.Spans == nil) {
		return nil, unavailable()
	}
	spans := make([]redact.Span, 0, len(reply.Spans))
	for _, s := range reply.Spans {
		if math.IsNaN(float64(s.Score)) || math.IsInf(float64(s.Score), 0) || s.Score <= 0 || s.Score > 1 || ctx.Err() != nil || text == nil || s.Start < 0 || s.End <= s.Start || s.End > len(*text) || !utf8.RuneStart((*text)[s.Start]) || (s.End < len(*text) && !utf8.RuneStart((*text)[s.End])) {
			return nil, unavailable()
		}
		spans = append(spans, redact.Span{Start: s.Start, End: s.End, Kind: s.Kind, Score: s.Score})
	}
	return spans, nil
}

type reply struct {
	Ready         bool   `json:"ready"`
	Error         string `json:"error"`
	Backend       string `json:"backend"`
	BackendDetail string `json:"backend_detail"`
	Spans         []struct {
		Start int     `json:"start"`
		End   int     `json:"end"`
		Kind  string  `json:"kind"`
		Score float32 `json:"score,omitempty"`
	} `json:"spans"`
}

func readReply(p *process) (reply, error) {
	var r reply
	if !p.output.Scan() {
		return r, errors.New("worker exited")
	}
	err := json.Unmarshal(p.output.Bytes(), &r)
	return r, err
}

func hashFile(r io.Reader) (string, int64, error) {
	h := sha256.New()
	n, err := io.Copy(h, r)
	return fmt.Sprintf("%x", h.Sum(nil)), n, err
}
