package privacymodel

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDownloadFailuresAndProgress(t *testing.T) {
	const body = "pinned download fixture"
	for _, scenario := range []struct {
		name       string
		status     int
		truncated  bool
		corrupt    bool
		persistent bool
		calls      int32
		wantError  string
	}{
		{name: "temporary server failure", status: 503, calls: 2},
		{name: "rate limited", status: 429, calls: 2},
		{name: "interrupted body", truncated: true, calls: 2},
		{name: "forbidden", status: 403, calls: 1, wantError: "HTTP 403"},
		{name: "missing", status: 404, calls: 1, wantError: "HTTP 404"},
		{name: "persistent failure", status: 502, persistent: true, calls: 3, wantError: "HTTP 502"},
		{name: "digest mismatch", corrupt: true, calls: 1, wantError: "SHA-256"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if n == 1 || scenario.persistent {
					if scenario.status != 0 {
						w.WriteHeader(scenario.status)
						fmt.Fprint(w, "untrusted error body with signed=private-query")
						return
					}
					if scenario.truncated {
						w.Header().Set("Content-Length", fmt.Sprint(len(body)))
						fmt.Fprint(w, body[:5])
						return
					}
					if scenario.corrupt {
						fmt.Fprint(w, strings.Repeat("x", len(body)))
						return
					}
				}
				fmt.Fprint(w, body)
			}))
			defer server.Close()
			m, err := New(context.Background(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			m.status.DownloadedBytes = 19 // A previous verified file.
			f, err := os.CreateTemp(t.TempDir(), "download")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			a := asset{URL: server.URL, Path: "model/test.onnx", Size: int64(len(body)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}
			err = m.download(a, f)
			if scenario.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), scenario.wantError) || !strings.Contains(err.Error(), a.Path) || strings.Contains(err.Error(), "private-query") {
					t.Fatal("missing or unsafe error details", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				f.Seek(0, io.SeekStart)
				got, err := io.ReadAll(f)
				if err != nil || string(got) != body || m.Status().DownloadedBytes != 19+int64(len(body)) {
					t.Fatal("retry corrupted data or double-counted progress", string(got), m.Status(), err)
				}
			}
			if calls.Load() != scenario.calls {
				t.Fatalf("requests = %d, want %d", calls.Load(), scenario.calls)
			}
		})
	}
}

func TestVerifiedDownloadCache(t *testing.T) {
	const body = "verified cache fixture"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	m, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	cache := t.TempDir()
	a := asset{URL: server.URL, Path: "model/sample", Size: int64(len(body)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}
	for i := 0; i < 2; i++ {
		m.mu.Lock()
		m.status.DownloadedBytes = 0 // Another installation attempt.
		m.mu.Unlock()
		if _, err = m.cachedDownload(cache, a); err != nil {
			t.Fatal(err)
		}
		if calls.Load() != 1 || m.Status().DownloadedBytes != a.Size {
			t.Fatal("verified file was downloaded again", calls.Load(), m.Status())
		}
	}
	// A matching filename and length alone must never be trusted.
	if err = os.WriteFile(filepath.Join(cache, a.SHA256), []byte(strings.Repeat("x", len(body))), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = m.cachedDownload(cache, a); err != nil || calls.Load() != 2 {
		t.Fatal("corrupt cache not replaced", calls.Load(), err)
	}
	entries, err := os.ReadDir(cache)
	if err != nil || len(entries) != 1 || entries[0].Name() != a.SHA256 {
		t.Fatal("partial download left behind", entries, err)
	}
}

func TestDownloadRetryAfter(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for _, value := range []string{"60", now.Add(time.Minute).Format(http.TimeFormat)} {
		if delay, retry := downloadRetry(&downloadStatusError{429, value}, 1, now); !retry || delay != time.Minute {
			t.Fatal("server cooldown not respected", delay, retry)
		}
	}
	if _, retry := downloadRetry(&downloadStatusError{429, "3600"}, 1, now); retry {
		t.Fatal("excessive cooldown retried early")
	}
}

func TestCancelDownloadRetry(t *testing.T) {
	requested := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested <- struct{}{}
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(429)
	}))
	defer server.Close()
	m, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	f, err := os.CreateTemp(t.TempDir(), "download")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	result := make(chan error, 1)
	go func() { result <- m.download(asset{URL: server.URL, Path: "model/sample"}, f) }()
	<-requested
	m.cancel()
	select {
	case err = <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation lost", err)
		}
	case <-time.After(time.Second):
		t.Fatal("retry wait ignored cancellation")
	}
}

func TestInstallErrorKeepsVerifiedFiles(t *testing.T) {
	var first, second atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first" {
			first.Add(1)
			fmt.Fprint(w, "abc")
		} else {
			second.Add(1)
			w.WriteHeader(403)
		}
	}))
	defer server.Close()
	dataDir := t.TempDir()
	m, err := New(context.Background(), dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := asset{URL: server.URL + "/first", Path: "model/first", Kind: "file", Size: 3, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}
	b := a
	b.URL, b.Path, b.SHA256 = server.URL+"/second", "model/second", fmt.Sprintf("%x", sha256.Sum256([]byte("def")))
	m.plan.Assets = []asset{a, b}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			m.Close()
			m, err = New(context.Background(), dataDir)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			m.plan.Assets = []asset{a, b}
		}
		if _, err = m.StartInstall(); err != nil {
			t.Fatal(err)
		}
		deadline := time.NewTimer(3 * time.Second)
		ticker := time.NewTicker(time.Millisecond)
		for m.Status().State != "error" {
			select {
			case <-ticker.C:
			case <-deadline.C:
				t.Fatal("failed install never reported error", m.Status())
			}
		}
		ticker.Stop()
		deadline.Stop()
		if !strings.Contains(m.Status().Error, "model/second") || !strings.Contains(m.Status().Error, "HTTP 403") {
			t.Fatal("install hid failure details", m.Status())
		}
	}
	if first.Load() != 1 || second.Load() != 2 {
		t.Fatal("restarted installation downloaded verified file again", first.Load(), second.Load())
	}
}

type signedURLFailure struct{}

func (signedURLFailure) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, &url.Error{Op: "Get", URL: "https://signed.invalid/?credential=do-not-display", Err: errors.New("connection refused")}
}

func TestDownloadDoesNotExposeSignedURL(t *testing.T) {
	m, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.client = &http.Client{Transport: signedURLFailure{}}
	f, err := os.CreateTemp(t.TempDir(), "download")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	err = m.download(asset{URL: "https://source.invalid/", Path: "model/sample"}, f)
	if err == nil || strings.Contains(err.Error(), "do-not-display") || !strings.Contains(err.Error(), "connection refused") {
		t.Fatal("signed redirect credentials exposed or cause hidden", err)
	}
}

// Opt-in exercises the actual pinned upstream downloads in an isolated tree.
func TestLiveDownloadInstallation(t *testing.T) {
	if os.Getenv("WINGSH_MODEL_LIVE_DOWNLOAD") != "1" {
		t.Skip("set WINGSH_MODEL_LIVE_DOWNLOAD=1 for real HTTP installation")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	m, err := New(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	result := make(chan error, 1)
	go func() { result <- m.install() }()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case err = <-result:
			if err != nil {
				var requestError *url.Error
				if errors.As(err, &requestError) {
					err = requestError.Err // Do not log signed redirect URLs.
				}
				t.Fatalf("install at %d bytes: %v", m.Status().DownloadedBytes, err)
			}
			if err = m.Check(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err = m.Detect(ctx, "My name is John Smith and I live at 123 Main Street, Boston, MA 02108."); err != nil {
				t.Fatal(err)
			}
			return
		case <-ticker.C:
			s := m.Status()
			t.Logf("%s: %.2f / %.2f MiB", s.State, float64(s.DownloadedBytes)/(1<<20), float64(s.DownloadBytes)/(1<<20))
		}
	}
}
