package sshconn

import (
	"context"
	"github.com/pkg/sftp"
)

// FileAccess replaces only the transport. Path checks, backup, metadata,
// conflict guards, commit and verification stay owned by the file module.
type FileAccess struct {
	Open  func(context.Context) (*sftp.Client, func(), error)
	Probe func(context.Context, []byte, int) ([]byte, error)
}
type fileAccessKey struct{}

func WithFileAccess(ctx context.Context, access FileAccess) context.Context {
	return context.WithValue(ctx, fileAccessKey{}, access)
}
func fileAccess(ctx context.Context) (FileAccess, bool) {
	access, ok := ctx.Value(fileAccessKey{}).(FileAccess)
	return access, ok
}
func FileMetadataScript() string { return safeMetadataProbe }
