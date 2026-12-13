package sshconn

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/pkg/sftp"
	"wingsh/internal/protocol"
)

type uploadProgressWriter struct {
	dst            io.Writer
	phase          string
	total, written int64
	progress       func(string, int64, int64) error
}

func (w *uploadProgressWriter) Write(b []byte) (int, error) {
	n, err := w.dst.Write(b)
	w.written += int64(n)
	if err == nil && n > 0 && w.progress != nil {
		err = w.progress(w.phase, w.written, w.total)
	}
	return n, err
}

// UploadSnapshot computes the digest on the server and receives only bounded
// progress frames. Large deployments do not require downloading the file again.
func (c *Connection) UploadSnapshot(ctx context.Context, name, phase string, progress func(string, int64, int64) error) (FileSnapshot, *protocol.FileMetadata, error) {
	var before os.FileInfo
	var resolved string
	err := c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		var err error
		resolved, err = c.checkedReadPath(f, name)
		if err != nil {
			return err
		}
		before, err = f.Lstat(resolved)
		if isMissing(err) {
			return nil
		}
		return err
	})
	if err != nil || before == nil {
		return FileSnapshot{}, nil, err
	}
	if !before.Mode().IsRegular() {
		return FileSnapshot{}, nil, protocol.Fail("REMOTE_PATH_INVALID", "上传目标必须为真实普通文件")
	}
	command := "if [ -x /usr/bin/python3 ]; then exec /usr/bin/python3 -I - " + Quote(resolved) + " upload; elif [ -x /usr/local/bin/python3 ]; then exec /usr/local/bin/python3 -I - " + Quote(resolved) + " upload; elif [ -x /opt/homebrew/bin/python3 ]; then exec /opt/homebrew/bin/python3 -I - " + Quote(resolved) + " upload; else exit 127; fi"
	session, release, err := c.ControlSession(ctx)
	if err != nil {
		return FileSnapshot{}, nil, err
	}
	defer release()
	output := &uploadProbeOutput{phase: phase, progress: progress}
	stderr := &limitBuffer{max: 4096}
	session.Stdout, session.Stderr = output, stderr
	session.Stdin = strings.NewReader(safeMetadataProbe)
	if progress != nil {
		if err = progress(phase, 0, before.Size()); err != nil {
			return FileSnapshot{}, nil, err
		}
	}
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = session.Close()
		<-done
		return FileSnapshot{}, nil, ctx.Err()
	}
	if output.err != nil {
		return FileSnapshot{}, nil, output.err
	}
	if err != nil {
		return FileSnapshot{}, nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "远端上传元数据或哈希校验失败: "+stderr.String())
	}
	if !output.complete || len(output.pending) != 0 || output.size != before.Size() {
		return FileSnapshot{}, nil, protocol.Fail("PROTOCOL_MISMATCH", "远端上传校验结果无效")
	}
	err = c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		after, err := f.Lstat(resolved)
		if err != nil {
			return err
		}
		if !sameSFTPReadFile(before, after) {
			return protocol.Fail("FILE_CONFLICT", "上传校验期间文件已变化")
		}
		return nil
	})
	if err != nil {
		return FileSnapshot{}, nil, err
	}
	return FileSnapshot{Exists: true, SHA256: output.hash, Mode: output.metadata.Mode}, &output.metadata, nil
}

type uploadProbeOutput struct {
	pending  []byte
	phase    string
	progress func(string, int64, int64) error
	metadata protocol.FileMetadata
	hash     string
	size     int64
	last     int64
	complete bool
	err      error
}

func (w *uploadProbeOutput) Write(b []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n := len(b)
	for len(b) > 0 {
		line, rest, found := bytes.Cut(b, []byte{'\n'})
		if len(w.pending)+len(line) > 8192 {
			w.err = protocol.Fail("PROTOCOL_MISMATCH", "上传校验响应过大")
			return 0, w.err
		}
		w.pending = append(w.pending, line...)
		if !found {
			break
		}
		var frame struct {
			protocol.FileMetadata
			Progress *int64 `json:"progress"`
			Size     int64  `json:"size"`
			SHA256   string `json:"sha256"`
		}
		w.err = json.Unmarshal(w.pending, &frame)
		w.pending = nil
		if w.err != nil {
			return 0, w.err
		}
		if w.complete || frame.Size < 0 {
			w.err = protocol.Fail("PROTOCOL_MISMATCH", "上传校验进度无效")
			return 0, w.err
		}
		if frame.Progress != nil {
			if *frame.Progress <= w.last || *frame.Progress > frame.Size {
				w.err = protocol.Fail("PROTOCOL_MISMATCH", "上传校验进度未前进")
				return 0, w.err
			}
			w.last = *frame.Progress
		} else {
			if !protocol.ValidSHA256(frame.SHA256) || frame.Mode == 0 || frame.Mode&^0777 != 0 {
				w.err = protocol.Fail("PROTOCOL_MISMATCH", "上传校验哈希或权限无效")
				return 0, w.err
			}
			w.complete = true
			w.hash = frame.SHA256
			w.metadata = frame.FileMetadata
			w.size = frame.Size
			w.last = frame.Size
		}
		if w.progress != nil {
			w.err = w.progress(w.phase, w.last, frame.Size)
			if w.err != nil {
				return 0, w.err
			}
		}
		b = rest
	}
	return n, nil
}
