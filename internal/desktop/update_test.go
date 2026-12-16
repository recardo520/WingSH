package desktop

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"wingsh/internal/update"
)

func TestUpdateAuthorization(t *testing.T) {
	s := New(nil)
	if _, err := s.CheckForUpdate(t.Context(), false); err == nil || err.Error() != "UPDATE_UNCONFIGURED" {
		t.Fatal(err)
	}
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "updates")
	u := &s.updates
	u.client, err = update.New("example/WingSH", base64.StdEncoding.EncodeToString(pub), "1.0.0", dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CheckForUpdate(t.Context(), true); err == nil || err.Error() != "UPDATE_NO_CACHE" {
		t.Fatal(err)
	}
	names := update.Names("2.0.0", runtime.GOOS, runtime.GOARCH)
	if len(names) == 0 {
		t.Skip("unsupported platform")
	}
	path := filepath.Join(dir, names[0])
	if err = os.WriteFile(path, []byte("valid"), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := update.Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	m := update.Manifest{Repository: "example/WingSH", Version: "2.0.0", Assets: []update.Asset{a}}
	data, err := m.Sign(key)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, update.ManifestName), data, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := s.CheckForUpdate(t.Context(), true)
	if err != nil || info.Ready != a.Name {
		t.Fatal(info, err)
	}
	if err = s.DownloadUpdate(t.Context(), "../other"); err == nil || err.Error() != "UPDATE_STALE" {
		t.Fatal(err)
	}
	if err = s.InstallUpdate("other"); err == nil || err.Error() != "UPDATE_STALE" {
		t.Fatal(err)
	}
	u.pending = a.Name
	if err = os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = BeginPendingUpdate(s); err == nil || err.Error() != "UPDATE_INVALID" || u.pending != "" || u.info.Ready != "" {
		t.Fatal("install failed to revalidate", err)
	}
	info, err = s.CheckForUpdate(t.Context(), true)
	if err != nil || !info.Damaged || info.Ready != "" || len(info.Packages) != 1 {
		t.Fatal("damaged package should permit redownload", info, err)
	}
	ctx, err := u.begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CheckForUpdate(t.Context(), true); err == nil || err.Error() != "UPDATE_BUSY" {
		t.Fatal(err)
	}
	StopUpdates(s)
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("shutdown did not cancel update")
	}
	u.end()
	if _, err = u.begin(t.Context()); err == nil {
		t.Fatal("check allowed after shutdown")
	}
}

func TestFinishPendingUpdateRequiresCleanShutdown(t *testing.T) {
	for _, shutdownErr := range []error{nil, errors.New("shutdown failed")} {
		s := New(nil)
		s.updates.stopped = true
		calls := 0
		s.updates.finish = func(commit bool) error {
			calls++
			if commit != (shutdownErr == nil) {
				t.Fatalf("commit=%v after shutdown error %v", commit, shutdownErr)
			}
			return nil
		}
		if err := FinishPendingUpdate(s, shutdownErr); !errors.Is(err, shutdownErr) {
			t.Fatal(err)
		}
		if err := FinishPendingUpdate(s, nil); err != nil || calls != 1 {
			t.Fatalf("unexpected repeat: %v, calls=%d", err, calls)
		}
	}
}
