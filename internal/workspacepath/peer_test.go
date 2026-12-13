package workspacepath

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyDirectoryRequiresTrustedContextAndStableIdentity(t *testing.T) {
	directory, other := t.TempDir(), t.TempDir()
	for _, tc := range []struct {
		name    string
		verify  func() (string, error)
		claimed string
		want    error
	}{
		{"missing peer", nil, directory, ErrDirectoryUnverified},
		{"lookup failed", func() (string, error) { return "", os.ErrPermission }, directory, ErrDirectoryUnverified},
		{"forged directory", func() (string, error) { return directory, nil }, other, ErrDirectoryMismatch},
		{"relative directory", func() (string, error) { return directory, nil }, ".", ErrDirectoryMismatch},
		{"valid directory", func() (string, error) { return directory, nil }, directory, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.verify != nil {
				ctx = WithDirectoryVerifier(ctx, tc.verify)
			}
			_, err := VerifyDirectory(ctx, tc.claimed)
			if !errors.Is(err, tc.want) {
				t.Fatal(err, tc.want)
			}
		})
	}
	calls := 0
	ctx := WithDirectoryVerifier(context.Background(), func() (string, error) {
		calls++
		if calls == 1 {
			return directory, nil
		}
		return other, nil
	})
	if _, err := VerifyDirectory(ctx, directory); !errors.Is(err, ErrDirectoryMismatch) {
		t.Fatal("concurrent chdir accepted", err)
	}
	ctx, cancel := context.WithCancel(WithDirectoryVerifier(context.Background(), func() (string, error) {
		t.Fatal("queried a canceled request")
		return directory, nil
	}))
	cancel()
	if _, err := VerifyDirectory(ctx, directory); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestVerifyDirectoryAcceptsDirectoryAliases(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "project")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(directory, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	ctx := WithDirectoryVerifier(context.Background(), func() (string, error) { return directory, nil })
	got, err := VerifyDirectory(ctx, alias)
	want, _ := Normalize(directory)
	if err != nil || got != want {
		t.Fatal(got, want, err)
	}
}
