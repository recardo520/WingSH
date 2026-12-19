package sshconn

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
)

type readFixture struct {
	opened atomic.Int32
	mutate func(string)
}

func (r *readFixture) Fileread(req *sftp.Request) (io.ReaderAt, error) {
	r.opened.Add(1)
	file, err := os.Open(req.Filepath)
	if err != nil {
		return nil, err
	}
	return &mutatingRead{File: file, change: func() {
		if r.mutate != nil {
			r.mutate(req.Filepath)
		}
	}}, nil
}
func (r *readFixture) Filewrite(*sftp.Request) (io.WriterAt, error) { return nil, os.ErrPermission }
func (r *readFixture) Filecmd(*sftp.Request) error                  { return os.ErrPermission }
func (r *readFixture) Filelist(req *sftp.Request) (sftp.ListerAt, error) {
	var info os.FileInfo
	var err error
	if req.Method == "Lstat" {
		info, err = os.Lstat(req.Filepath)
	} else {
		info, err = os.Stat(req.Filepath)
	}
	if err != nil {
		return nil, err
	}
	return oneFileInfo{info}, nil
}
func (r *readFixture) Lstat(req *sftp.Request) (sftp.ListerAt, error) {
	info, err := os.Lstat(req.Filepath)
	if err != nil {
		return nil, err
	}
	return oneFileInfo{info}, nil
}
func (r *readFixture) Readlink(name string) (string, error) { return os.Readlink(name) }

type oneFileInfo []os.FileInfo

func (l oneFileInfo) ListAt(p []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(p, l[offset:])
	return n, io.EOF
}

type mutatingRead struct {
	*os.File
	once   sync.Once
	change func()
}

func (r *mutatingRead) ReadAt(p []byte, offset int64) (int, error) {
	n, err := r.File.ReadAt(p, offset)
	r.once.Do(r.change)
	return n, err
}

func sftpReadFixture(t *testing.T, handler func(ssh.Channel)) *Connection {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	_, client := fixtureSSH(t, signer, handler)
	c := &Connection{Client: client, Platform: "darwin/arm64", done: make(chan struct{})}
	t.Cleanup(c.Close)
	return c
}

func TestAgentlessSFTPReadChecksAndBounds(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "config")
	data := "configuration\n"
	if err := os.WriteFile(name, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := &readFixture{}
	c := sftpReadFixture(t, func(ch ssh.Channel) {
		server := sftp.NewRequestServer(ch, sftp.Handlers{FileGet: fixture, FilePut: fixture, FileCmd: fixture, FileList: fixture})
		defer server.Close()
		_ = server.Serve()
	})
	got, err := c.ReadTextFile(context.Background(), name)
	if err != nil || string(got.Data) != data || got.SHA256 != fileSHA([]byte(data)) || got.Mode != 0600 {
		t.Fatal(got, err)
	}
	missing, err := c.ReadFile(context.Background(), filepath.Join(dir, "missing"))
	if err != nil || missing.Exists {
		t.Fatal(missing, err)
	}
	for _, tc := range []struct {
		name    string
		prepare func() string
		code    string
	}{
		{"file_link", func() string {
			p := filepath.Join(dir, "file-link")
			if err := os.Symlink(name, p); err != nil {
				t.Fatal(err)
			}
			return p
		}, "REMOTE_PATH_INVALID"},
		{"parent_link", func() string {
			p := filepath.Join(dir, "parent-link")
			if err := os.Symlink(dir, p); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(p, "config")
		}, "REMOTE_PATH_INVALID"},
		{"unsafe_parent", func() string {
			p := filepath.Join(dir, "unsafe")
			if err := os.Mkdir(p, 0777); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, 0777); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(p, "config"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(p, "config")
		}, "PERMISSION_DENIED"},
		{"directory", func() string { return dir }, "REMOTE_PATH_INVALID"},
		{"text_limit", func() string {
			p := filepath.Join(dir, "large")
			if err := os.WriteFile(p, []byte(strings.Repeat("x", protocol.MaxTextFileBytes+1)), 0600); err != nil {
				t.Fatal(err)
			}
			return p
		}, "QUOTA_EXCEEDED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := tc.prepare()
			count := fixture.opened.Load()
			_, err := c.ReadTextFile(context.Background(), target)
			var pe *protocol.Error
			if !errors.As(err, &pe) || pe.Code != tc.code {
				t.Fatal(err)
			}
			if fixture.opened.Load() != count {
				t.Fatal("unsafe file was opened")
			}
		})
	}
	t.Run("binary_limit", func(t *testing.T) {
		p := filepath.Join(dir, "huge")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Truncate(protocol.MaxFileBytes + 1); err != nil {
			t.Fatal(err)
		}
		f.Close()
		_, err = c.ReadFile(context.Background(), p)
		var pe *protocol.Error
		if !errors.As(err, &pe) || pe.Code != "QUOTA_EXCEEDED" {
			t.Fatal(err)
		}
	})
}

func TestAgentlessSFTPReadRejectsConcurrentChange(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "config")
	if err := os.WriteFile(name, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := &readFixture{mutate: func(p string) { _ = os.WriteFile(p, []byte("changed-and-grown"), 0600) }}
	c := sftpReadFixture(t, func(ch ssh.Channel) {
		server := sftp.NewRequestServer(ch, sftp.Handlers{FileGet: fixture, FilePut: fixture, FileCmd: fixture, FileList: fixture})
		defer server.Close()
		_ = server.Serve()
	})
	_, err = c.ReadFile(context.Background(), name)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code != "FILE_CONFLICT" {
		t.Fatal(err)
	}
}

// Model Darwin system directories over SFTP without changing the host's /private.
type darwinReadFixture struct {
	readFixture
	root        os.FileInfo
	privateMode os.FileMode
}

type darwinDirectoryInfo struct {
	os.FileInfo
	mode os.FileMode
}

func (i darwinDirectoryInfo) Mode() os.FileMode { return i.mode }
func (i darwinDirectoryInfo) IsDir() bool       { return i.mode.IsDir() }
func (i darwinDirectoryInfo) Uid() uint32       { return 0 }
func (i darwinDirectoryInfo) Gid() uint32       { return 0 }

func (r *darwinReadFixture) Lstat(req *sftp.Request) (sftp.ListerAt, error) {
	mode := os.ModeDir | os.FileMode(0755)
	switch req.Filepath {
	case "/":
	case "/tmp":
		mode = os.ModeSymlink | 0777
	case "/private":
		mode = os.ModeDir | r.privateMode
	case "/private/tmp":
		mode = os.ModeDir | os.ModeSticky | 0777
	default:
		return nil, os.ErrNotExist
	}
	return oneFileInfo{darwinDirectoryInfo{FileInfo: r.root, mode: mode}}, nil
}

func (r *darwinReadFixture) Readlink(name string) (string, error) {
	if name == "/tmp" {
		return "private/tmp", nil
	}
	return "", os.ErrNotExist
}

func TestAgentlessSFTPReadDarwinPrivatePermissions(t *testing.T) {
	root, err := os.Lstat("/")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		mode os.FileMode
		code string
	}{
		{"trusted", 0755, ""},
		{"world_writable", 0777, "PERMISSION_DENIED"},
		{"sticky", 0777 | os.ModeSticky, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := &darwinReadFixture{root: root, privateMode: tc.mode}
			c := sftpReadFixture(t, func(ch ssh.Channel) {
				server := sftp.NewRequestServer(ch, sftp.Handlers{FileGet: fixture, FilePut: fixture, FileCmd: fixture, FileList: fixture})
				defer server.Close()
				_ = server.Serve()
			})
			var resolved string
			err := c.WithOrdinarySFTP(context.Background(), false, func(f *sftp.Client) error {
				var err error
				resolved, err = c.checkedReadPath(f, "/tmp/config")
				return err
			})
			if tc.code != "" {
				var pe *protocol.Error
				if !errors.As(err, &pe) || pe.Code != tc.code {
					t.Fatal(resolved, err)
				}
			} else if err != nil || resolved != "/private/tmp/config" {
				t.Fatal(resolved, err)
			}
		})
	}
}

func TestAgentlessSFTPReadCancelPreservesExec(t *testing.T) {
	c := sftpReadFixture(t, nil) // server deliberately withholds subsystem handshake
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := c.ReadFile(ctx, "/etc/config")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	out, err := c.Fixed(context.Background(), "health", 1024)
	if err != nil || string(out) != "healthy" || !c.Alive() {
		t.Fatal(string(out), err)
	}
}

func TestFileCommitGateScopeAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		unlock, err := lockFileCommit(t.Context(), "host", "/config")
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range [][2]string{{"host", "/other"}, {"other", "/config"}} {
			release, err := lockFileCommit(t.Context(), key[0], key[1])
			if err != nil {
				t.Fatal(err)
			}
			release()
		}
		ctx, cancel := context.WithCancel(t.Context())
		waiting := make(chan error, 1)
		go func() {
			release, err := lockFileCommit(ctx, "host", "/config")
			if err == nil {
				release()
			}
			waiting <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-waiting; !errors.Is(err, context.Canceled) {
			t.Fatal("same target did not wait for cancellation", err)
		}
		unlock()
		release, err := lockFileCommit(t.Context(), "host", "/config")
		if err != nil {
			t.Fatal(err)
		}
		release()
	})
}
