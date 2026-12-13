package privacymodel

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

// Re-execute the test binary as a verified stdio worker to test cold-load
// deadlines without Python, network downloads or production-only test hooks.
func TestMain(m *testing.M) {
	if len(os.Args) == 5 && os.Args[1] == "--model" && os.Args[3] == "--cache" {
		var config struct {
			StartupMS   int    `json:"startup_ms"`
			InferenceMS int    `json:"inference_ms"`
			Value       string `json:"value"`
			Counter     string `json:"counter"`
		}
		b, err := os.ReadFile(filepath.Join(os.Args[2], "fixture.json"))
		if err != nil || json.Unmarshal(b, &config) != nil {
			os.Exit(2)
		}
		time.Sleep(time.Duration(config.StartupMS) * time.Millisecond)
		fmt.Println(`{"ready":true}`)
		decoder, encoder := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
		for {
			var req map[string]any
			if err := decoder.Decode(&req); err != nil {
				os.Exit(0)
			}
			if req["ping"] == true {
				_ = encoder.Encode(map[string]any{"ready": true})
			} else {
				if config.Counter != "" {
					f, err := os.OpenFile(config.Counter, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
					if err != nil {
						os.Exit(3)
					}
					_, err = f.WriteString("detect\n")
					closeErr := f.Close()
					if err != nil || closeErr != nil {
						os.Exit(3)
					}
				}
				time.Sleep(time.Duration(config.InferenceMS) * time.Millisecond)
				spans := []redact.Span{}
				if text, ok := req["text"].(string); ok && config.Value != "" {
					if at := strings.Index(text, config.Value); at >= 0 {
						spans = append(spans, redact.Span{Start: at, End: at + len(config.Value), Kind: "private_person", Score: 1})
					}
				}
				_ = encoder.Encode(map[string]any{"spans": spans})
			}
		}
	}
	os.Exit(m.Run())
}

func workerFixture(t *testing.T, config string) *Manager {
	t.Helper()
	m, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if err = os.MkdirAll(filepath.Join(m.dir, "model"), 0700); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(executable)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.OpenFile(filepath.Join(m.dir, "fixture-worker"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(dst, hash), src)
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		t.Fatal(copyErr, closeErr)
	}
	if err = os.WriteFile(filepath.Join(m.dir, "model", "fixture.json"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	m.workerPath = filepath.Join(m.dir, "fixture-worker")
	m.workerHash = fmt.Sprintf("%x", hash.Sum(nil))
	m.plan.Files = []installedFile{
		{Path: "fixture-worker", Size: n, SHA256: fmt.Sprintf("%x", hash.Sum(nil))},
		{Path: "model/fixture.json", Size: int64(len(config)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(config)))},
	}
	return m
}

func TestColdStartupBudgetIsSeparateFromInference(t *testing.T) {
	m := workerFixture(t, `{"startup_ms":250,"inference_ms":0}`)
	m.timeout = 100 * time.Millisecond
	m.startupTimeout = 2 * time.Second
	started := time.Now()
	if _, err := m.Detect(context.Background(), "fixture"); err != nil {
		t.Fatal("cold startup consumed inference budget", err)
	}
	if time.Since(started) < 250*time.Millisecond {
		t.Fatal("fixture startup was not exercised")
	}
	if err := m.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestColdStartupTimeoutReapsWorker(t *testing.T) {
	m := workerFixture(t, `{"startup_ms":2000,"inference_ms":0}`)
	m.timeout, m.startupTimeout = 100*time.Millisecond, 100*time.Millisecond
	started := time.Now()
	if _, err := m.Detect(context.Background(), "fixture"); err == nil {
		t.Fatal("unready model accepted")
	}
	if time.Since(started) > time.Second {
		t.Fatal("startup not bounded")
	}
	m.processMu.Lock()
	p := m.worker
	m.processMu.Unlock()
	if p != nil {
		t.Fatal("timed out startup survived")
	}
}

func TestCancelledReaderDoesNotKillSharedStartup(t *testing.T) {
	m := workerFixture(t, `{"startup_ms":350,"inference_ms":0}`)
	m.startupTimeout = 5 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := m.Check(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("caller did not stop waiting", err)
	}
	m.processMu.Lock()
	p := m.worker
	m.processMu.Unlock()
	if p == nil {
		t.Fatal("caller cancellation killed shared worker")
	}
	if err := m.Check(context.Background()); err != nil {
		t.Fatal("shared startup did not complete", err)
	}
	m.processMu.Lock()
	same := m.worker == p
	m.processMu.Unlock()
	if !same {
		t.Fatal("healthy worker was restarted after caller cancellation")
	}
}

func TestWarmInferenceStillUsesShortDeadline(t *testing.T) {
	m := workerFixture(t, `{"startup_ms":0,"inference_ms":2000}`)
	m.timeout = 100 * time.Millisecond
	m.startupTimeout = 2 * time.Second
	if err := m.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	_, err := m.Detect(context.Background(), "fixture")
	var failure *protocol.Error
	if !errors.As(err, &failure) || failure.Code != "REDACTION_MODEL_UNAVAILABLE" || failure.Details["reason"] != "timeout" {
		t.Fatal("hung inference accepted or timeout classification lost", err)
	}
	if time.Since(started) > time.Second {
		t.Fatal("inference inherited cold-start budget")
	}
}

type cachedTransport struct{ files map[string]string }

func (c cachedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p, ok := c.files[r.URL.String()]
	if !ok {
		return nil, fmt.Errorf("unexpected download")
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: 200, Body: f, Header: make(http.Header)}, nil
}
func TestDefaultNoDownloadOrProcess(t *testing.T) {
	dir := t.TempDir()
	m, err := New(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if m.Status().State != "not_installed" || m.worker != nil {
		t.Fatal(m.Status())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("default caused filesystem work", entries, err)
	}
	if err = m.Check(context.Background()); err == nil {
		t.Fatal("missing model accepted")
	}
}
func TestDownloadAndInstalledIntegrity(t *testing.T) {
	m, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := asset{URL: "https://test.invalid/file", Size: 3, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}
	src := filepath.Join(t.TempDir(), "source")
	os.WriteFile(src, []byte("abd"), 0600)
	m.client = &http.Client{Transport: cachedTransport{map[string]string{a.URL: src}}}
	f, err := os.CreateTemp(t.TempDir(), "dst")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = m.download(a, f); err == nil {
		t.Fatal("tampered asset accepted")
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "sample"), []byte("abc"), 0600)
	m.plan.Files = []installedFile{{Path: "sample", Size: 3, SHA256: a.SHA256}}
	if err = m.verify(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "sample"), []byte("abd"), 0600)
	if err = m.verify(context.Background(), dir); err == nil {
		t.Fatal("installed tamper accepted")
	}
	os.WriteFile(filepath.Join(dir, "sample"), []byte("abc"), 0600)
	os.WriteFile(filepath.Join(dir, "injected.py"), []byte("pass"), 0600)
	if err = m.verify(context.Background(), dir); err == nil {
		t.Fatal("extra code accepted")
	}
}
func TestRejectArchiveTraversal(t *testing.T) {
	for _, name := range []string{"../escape", "/absolute", "python/../../escape", "python\\escape"} {
		t.Run(name, func(t *testing.T) {
			var b bytes.Buffer
			gz := gzip.NewWriter(&b)
			tw := tar.NewWriter(gz)
			tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: 1})
			tw.Write([]byte("x"))
			tw.Close()
			gz.Close()
			f := filepath.Join(t.TempDir(), "archive")
			os.WriteFile(f, b.Bytes(), 0600)
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if err = extract(root, f, asset{Kind: "tar"}); err == nil {
				t.Fatal("unsafe path accepted")
			}
		})
	}
}

// Opt-in uses only pinned, previously downloaded artifacts in an isolated data
// directory. Ordinary unit tests never download or require an installed model.
func TestRealModel(t *testing.T) {
	cache := os.Getenv("WINGSH_MODEL_ARTIFACT_CACHE")
	if cache == "" {
		t.Skip("set WINGSH_MODEL_ARTIFACT_CACHE for real inference")
	}
	m, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if path := os.Getenv("WINGSH_NATIVE_WORKER"); path != "" {
		m.workerPath = path
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		m.workerHash, _, err = hashFile(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{}
	for _, a := range m.plan.Assets {
		files[a.URL] = filepath.Join(cache, a.SHA256)
	}
	m.client = &http.Client{Transport: cachedTransport{files}}
	if _, err = m.StartInstall(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		s := m.Status()
		if s.State == "ready" {
			break
		}
		if s.State == "error" {
			t.Fatal(s)
		}
		if time.Now().After(deadline) {
			t.Fatal("install timed out", s)
		}
		time.Sleep(20 * time.Millisecond)
	}
	samples := []string{"My name is John Smith and I live at 123 Main Street, Boston, MA 02108.", "联系人：张三，家庭住址：北京市朝阳区建国路88号。", strings.Repeat("ordinary diagnostic output ", 260) + "联系人：张三，家庭住址：北京市朝阳区建国路88号。"}
	for _, sample := range samples {
		spans, err := m.Detect(context.Background(), sample)
		if err != nil {
			t.Fatal(err)
		}
		if len(spans) == 0 {
			t.Fatal("model found no synthetic PII")
		}
		foundChinese := false
		foundAddress := false
		for _, s := range spans {
			if !utf8.ValidString(sample[s.Start:s.End]) {
				t.Fatal("invalid Unicode offsets", s)
			}
			t.Logf("%s %q [%d,%d)", s.Kind, sample[s.Start:s.End], s.Start, s.End)
			if s.Kind == "private_address" && (strings.Contains(sample[s.Start:s.End], "北京市朝阳区建国路88号") || strings.Contains(sample[s.Start:s.End], "123 Main Street")) {
				foundAddress = true
			}
			if strings.Contains(sample[s.Start:s.End], "张三") {
				foundChinese = true
			}
		}
		if !foundAddress {
			t.Fatal("representative address not detected")
		}
		if strings.Contains(sample, "张三") && !foundChinese {
			t.Fatal("Chinese/long-window span not detected")
		}
	}
	config := redact.DefaultConfig()
	config.Mode = "rules+model"
	engine := redact.New(config, nil)
	engine.Detector = m
	filtered, err := engine.Filter(context.Background(), samples[0]+" PASSWORD=fixture-password")
	if err != nil || strings.Contains(filtered, "John Smith") || strings.Contains(filtered, "fixture-password") {
		t.Fatal("pipeline leak", filtered, err)
	}
	stream := redact.NewStream(engine)
	if err = stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "My name is John "}}, 1, false); err != nil {
		t.Fatal(err)
	}
	if err = stream.Append([]protocol.OutputEvent{{Seq: 2, Stream: "stdout", Text: "Smith and I live at 123 Main Street, Boston, MA 02108.\n"}}, 1, true); err != nil {
		t.Fatal(err)
	}
	page, err := stream.Page(0, 1)
	if err != nil || page.NextAfter != 2 {
		t.Fatal(page, err)
	}
	for _, event := range page.Events {
		if strings.Contains(event.Text, "John Smith") || strings.Contains(event.Text, "123 Main") {
			t.Fatal("stream model leak", event)
		}
	}
	screen, err := engine.FilterScreen(context.Background(), protocol.TerminalScreen{Lines: []string{"My name is John", " Smith and I live at 123 Main Street, Boston, MA 02108."}, ANSI: "raw synthetic sample"})
	if err != nil || screen.ANSI != "" || strings.Contains(strings.Join(screen.Lines, ""), "John Smith") {
		t.Fatal("screen model leak", screen, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = m.Detect(context.Background(), samples[0]) }()
	}
	wg.Wait()
	m.processMu.Lock()
	p := m.worker
	m.processMu.Unlock()
	if p == nil {
		t.Fatal("worker missing")
	}
	p.cmd.Process.Kill()
	<-p.done
	if err = m.Check(context.Background()); err == nil {
		t.Fatal("crashed sidecar accepted")
	}
	if err = m.Check(context.Background()); err != nil {
		t.Fatal("worker did not recover", err)
	}
	m.stop()
	f := filepath.Join(m.dir, "model", "labels.json")
	os.WriteFile(f, []byte("tampered"), 0600)
	if err = m.Check(context.Background()); err == nil {
		t.Fatal("tampered model loaded")
	}
}

func TestWorkerFixture(t *testing.T) {
	if os.Getenv("WINGSH_TEST_HUNG_WORKER") != "1" {
		return
	}
	// Wait for termination, without acknowledging the parent's request.
	time.Sleep(time.Hour)
	os.Exit(0)
}
func TestInferenceTimeoutAndAdmission(t *testing.T) {
	m, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.timeout = 80 * time.Millisecond
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run=^TestWorkerFixture$")
	cmd.Env = append(os.Environ(), "WINGSH_TEST_HUNG_WORKER=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &process{cmd: cmd, input: input, output: bufio.NewScanner(output), done: make(chan struct{})}
	m.worker = p
	go func() { _ = cmd.Wait(); close(p.done) }()
	started := time.Now()
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := m.Detect(context.Background(), "synthetic fixture"); err == nil {
				t.Error("hung model accepted")
			}
		}()
	}
	wg.Wait()
	if time.Since(started) > time.Second {
		t.Fatal("unbounded inference/queue timeout")
	}
}

func TestFailedInstallRestoresPreviousTree(t *testing.T) {
	m, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = os.MkdirAll(m.dir, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(m.dir, "previous-install")
	if err = os.WriteFile(marker, []byte("recoverable previous tree"), 0600); err != nil {
		t.Fatal(err)
	}
	m.plan.Assets = nil
	m.plan.Files = []installedFile{{Path: "missing-model", Size: 1, SHA256: "invalid"}}
	if err = m.install(); err == nil {
		t.Fatal("incomplete install accepted")
	}
	b, err := os.ReadFile(marker)
	if err != nil || string(b) != "recoverable previous tree" {
		t.Fatal("previous install lost", err)
	}
	if _, err = os.Lstat(m.dir + ".previous"); !os.IsNotExist(err) {
		t.Fatal("rollback not atomic", err)
	}
}
