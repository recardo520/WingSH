package privacymodel

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"wingsh/internal/protocol"
)

func pinnedWorkerFixture(t *testing.T) *Manager {
	t.Helper()
	m := workerFixture(t, `{"value":"FixturePerson"}`)
	m.workerSource = filepath.Join(t.TempDir(), "bundled-worker")
	if err := os.Rename(m.workerPath, m.workerSource); err != nil {
		t.Fatal(err)
	}
	m.workerPath = filepath.Join(t.TempDir(), m.workerHash, filepath.Base(m.workerSource))
	// Production model manifests contain only model data; the helper ships
	// independently in the application bundle.
	m.plan.Files = m.plan.Files[1:]
	if err := m.prepareWorker(); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPinnedWorkerSurvivesBundleReplacementBeforeFirstUse(t *testing.T) {
	m := pinnedWorkerFixture(t)
	if err := os.WriteFile(m.workerSource+".replacement", []byte("different build helper"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(m.workerSource+".replacement", m.workerSource); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		spans, err := m.Detect(context.Background(), "FixturePerson")
		if err != nil || len(spans) != 1 {
			t.Fatal("bundle update disabled this desktop's verified worker", spans, err)
		}
		m.stop()
	}
}

func TestPinnedWorkerIntegrityAndStartupDiagnostics(t *testing.T) {
	for _, scenario := range []string{"cache-tampered", "bundle-mismatch", "bundle-missing", "cache-recreated"} {
		t.Run(scenario, func(t *testing.T) {
			m := pinnedWorkerFixture(t)
			reason := "worker_integrity_mismatch"
			switch scenario {
			case "cache-tampered":
				if err := os.Chmod(m.workerPath, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(m.workerPath, []byte("untrusted helper"), 0700); err != nil {
					t.Fatal(err)
				}
			case "bundle-mismatch", "bundle-missing", "cache-recreated":
				if err := os.Remove(m.workerPath); err != nil {
					t.Fatal(err)
				}
				if scenario == "bundle-mismatch" {
					if err := os.WriteFile(m.workerSource, []byte("different build helper"), 0700); err != nil {
						t.Fatal(err)
					}
				} else if scenario == "bundle-missing" {
					if err := os.Remove(m.workerSource); err != nil {
						t.Fatal(err)
					}
					reason = "worker_missing"
				}
			}
			err := m.Check(context.Background())
			if scenario == "cache-recreated" {
				if err != nil {
					t.Fatal("authentic helper could not restore missing cache", err)
				}
				return
			}
			var failure *protocol.Error
			if !errors.As(err, &failure) || failure.Code != "REDACTION_MODEL_UNAVAILABLE" || failure.Details["reason"] != reason {
				t.Fatal("startup lost its actionable cause", err)
			}
			status := m.Status()
			if status.State != "error" || status.Error != failure.Message || strings.Contains(status.Error, m.workerSource) {
				t.Fatal("GUI lost safe startup diagnostics", status)
			}
			m.processMu.Lock()
			defer m.processMu.Unlock()
			if m.worker != nil {
				t.Fatal("unverified helper was started")
			}
		})
	}
}

func TestNativeWorkerIntegrity(t *testing.T) {
	m := workerFixture(t, `{}`)
	if err := m.verifyWorker(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.workerPath, []byte("modified native helper"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.verifyWorker(); err == nil {
		t.Fatal("modified native code accepted")
	}
	m.workerHash = ""
	if err := m.verifyWorker(); err == nil {
		t.Fatal("unidentified worker accepted")
	}
}

func TestReuseVerifiedOldModelWithoutChangingOldInstall(t *testing.T) {
	root := t.TempDir()
	m, err := New(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	old := filepath.Join(root, "models", "astrlink-guard-old", "model")
	cache := filepath.Join(root, "cache")
	for _, dir := range []string{old, cache} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(old, "tokenizer.json")
	if err = os.WriteFile(source, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	a := asset{Path: "model/tokenizer.json", Kind: "file", Size: 3, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("abc")))}
	ok, err := m.reuseInstalled(cache, a)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, path := range []string{source, filepath.Join(cache, a.SHA256)} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "abc" {
			t.Fatal(path, err)
		}
	}
	if err = os.Remove(filepath.Join(cache, a.SHA256)); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(source, []byte("abd"), 0600); err != nil {
		t.Fatal(err)
	}
	if ok, err = m.reuseInstalled(cache, a); err != nil || ok {
		t.Fatal("unverified old model reused", ok, err)
	}
	if _, err = os.Stat(filepath.Join(cache, a.SHA256)); !os.IsNotExist(err) {
		t.Fatal("invalid artifact published", err)
	}
}

func TestNativeManifestHasNoDownloadedRuntime(t *testing.T) {
	m, err := New(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if m.Status().DownloadBytes > 41_000_000 {
		t.Fatal("download includes a runtime", m.Status())
	}
	for _, a := range m.plan.Assets {
		if a.Kind != "file" || len(a.Path) < 6 || a.Path[:6] != "model/" {
			t.Fatal("unexpected runtime asset", a.Path)
		}
	}
}
