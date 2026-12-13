package workspacepath

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type directoryVerifierKey struct{}

var ErrDirectoryUnverified = errors.New("cannot verify IPC peer directory")
var ErrDirectoryMismatch = errors.New("reported directory differs from IPC peer directory")

// WithDirectoryVerifier carries transport-owned process information, never a
// PID or directory decoded from an RPC request. The verifier lives as long as
// the accepted connection and must reject an exited/replaced process.
func WithDirectoryVerifier(ctx context.Context, verify func() (string, error)) context.Context {
	return context.WithValue(ctx, directoryVerifierKey{}, verify)
}

func VerifyDirectory(ctx context.Context, claimed string) (string, error) {
	verify, ok := ctx.Value(directoryVerifierKey{}).(func() (string, error))
	if !ok || verify == nil {
		return "", ErrDirectoryUnverified
	}
	read := func() (string, os.FileInfo, error) {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		value, err := verify()
		if err != nil || !filepath.IsAbs(value) {
			return "", nil, fmt.Errorf("%w: %v", ErrDirectoryUnverified, err)
		}
		value, err = Normalize(value)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %v", ErrDirectoryUnverified, err)
		}
		info, err := os.Stat(value)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %v", ErrDirectoryUnverified, err)
		}
		return value, info, nil
	}
	_, before, err := read()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(claimed) || len(claimed) > 64<<10 {
		return "", ErrDirectoryMismatch
	}
	canonical, err := Normalize(claimed)
	if err != nil {
		return "", ErrDirectoryMismatch
	}
	info, err := os.Stat(canonical)
	if err != nil || !os.SameFile(before, info) {
		return "", ErrDirectoryMismatch
	}
	// Recheck after path resolution so a concurrent chdir cannot silently select
	// a project using a stale sample. The returned path comes from the OS.
	directory, after, err := read()
	if err != nil {
		return "", err
	}
	if !os.SameFile(before, after) {
		return "", ErrDirectoryMismatch
	}
	return directory, nil
}
