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
		directory, info, err := normalizeDirectory(value)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %v", ErrDirectoryUnverified, err)
		}
		// The CLI resolves aliases before sending. Never look up an RPC-supplied
		// path on the desktop, even to check whether it names the same directory.
		if len(claimed) > 64<<10 || (claimed != directory && claimed != filepath.Clean(value)) {
			return "", nil, ErrDirectoryMismatch
		}
		return directory, info, nil
	}
	first, before, err := read()
	if err != nil {
		return "", err
	}
	// Recheck after path resolution so a concurrent chdir cannot silently select
	// a project using a stale sample. The returned path comes from the OS.
	directory, after, err := read()
	if err != nil {
		return "", err
	}
	if first != directory || !os.SameFile(before, after) {
		return "", ErrDirectoryMismatch
	}
	return directory, nil
}
