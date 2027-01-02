package sshconn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"

	"github.com/pkg/sftp"
	"wingsh/internal/protocol"
)

const maxSymlinkProbesPerList = 200

// OpenOrdinarySFTP opens an isolated SFTP subsystem on an ordinary session
// channel from the connection's channelPool.
func (c *Connection) OpenOrdinarySFTP(ctx context.Context, transfer bool) (*sftp.Client, func(), error) {
	if !c.Alive() {
		return nil, nil, protocol.Fail("CONNECTION_UNAVAILABLE", "SSH 已断开")
	}
	session, releaseSession, err := c.Session(ctx)
	if err != nil {
		return nil, nil, err
	}
	stopHandshake := context.AfterFunc(ctx, func() { _ = session.Close() })
	var client *sftp.Client
	var stdin io.WriteCloser
	var stdout io.Reader
	stdin, err = session.StdinPipe()
	if err == nil {
		stdout, err = session.StdoutPipe()
	}
	session.Stderr = io.Discard
	if err == nil {
		err = session.RequestSubsystem("sftp")
	}
	if err == nil {
		opts := []sftp.ClientOption{
			sftp.MaxPacket(32 << 10),
		}
		if transfer {
			opts = append(opts,
				sftp.UseConcurrentReads(true),
				sftp.UseConcurrentWrites(true),
				sftp.MaxConcurrentRequestsPerFile(64),
			)
		} else {
			opts = append(opts, sftp.MaxConcurrentRequestsPerFile(16))
		}
		client, err = sftp.NewClientPipe(stdout, stdin, opts...)
	}
	stopHandshake()
	if ctx.Err() != nil {
		if client != nil {
			_ = client.Close()
		}
		releaseSession()
		return nil, nil, ctx.Err()
	}
	if err != nil {
		if client != nil {
			_ = client.Close()
		}
		releaseSession()
		if !c.Alive() {
			return nil, nil, protocol.Fail("CONNECTION_UNAVAILABLE", "SSH 已断开")
		}
		return nil, nil, protocol.Fail("SFTP_UNAVAILABLE", "SFTP 子系统不可用: "+err.Error())
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			_ = client.Close()
			releaseSession()
		})
	}
	return client, release, nil
}

// WithOrdinarySFTP runs fn against a dedicated ordinary-channel SFTP client and
// guarantees closing only that session on completion or context cancellation.
func (c *Connection) WithOrdinarySFTP(ctx context.Context, transfer bool, fn func(*sftp.Client) error) error {
	open := func() (*sftp.Client, func(), error) { return c.OpenOrdinarySFTP(ctx, transfer) }
	if access, ok := fileAccess(ctx); ok {
		open = func() (*sftp.Client, func(), error) { return access.Open(ctx) }
	}
	client, release, err := open()
	if err != nil {
		return err
	}
	closeDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		release()
		close(closeDone)
	})
	err = fn(client)
	if !stop() {
		<-closeDone
	}
	release()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return c.classifySFTPError(err)
}

func (c *Connection) classifySFTPError(err error) error {
	if err == nil {
		return nil
	}
	var typed *protocol.Error
	if errors.As(err, &typed) {
		return typed
	}
	if !c.Alive() || errors.Is(err, sftp.ErrSSHFxConnectionLost) || errors.Is(err, sftp.ErrSSHFxNoConnection) {
		return protocol.Fail("CONNECTION_UNAVAILABLE", "SSH 连接已断开")
	}
	if isMissing(err) {
		return protocol.Fail("NOT_FOUND", "远端路径不存在")
	}
	if errors.Is(err, os.ErrPermission) || os.IsPermission(err) || sftpErrorCode(err) == 3 {
		return protocol.Fail("PERMISSION_DENIED", "远端权限不足")
	}
	switch sftpErrorCode(err) {
	case 4: // SSH_FX_FAILURE
		return protocol.Fail("SFTP_ERROR", "远端 SFTP 操作失败（可能因权限受限、目录非空或磁盘空间不足）")
	case 8: // SSH_FX_OP_UNSUPPORTED
		return protocol.Fail("CAPABILITY_UNSUPPORTED", "远端 SFTP 服务端不支持此操作")
	}
	if isSFTPTransportError(err) {
		return protocol.Fail("CONNECTION_UNAVAILABLE", "SFTP 传输中断: "+err.Error())
	}
	return err
}

func (c *Connection) SFTPHome(ctx context.Context) (string, error) {
	if protocol.ValidSFTPPath(c.Home) {
		return c.Home, nil
	}
	var resolved string
	err := c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		p, e := f.RealPath(".")
		if e != nil {
			return e
		}
		resolved = path.Clean(p)
		return nil
	})
	if err != nil {
		return "", err
	}
	if !protocol.ValidSFTPPath(resolved) {
		return "/", nil
	}
	return resolved, nil
}

func (c *Connection) SFTPList(ctx context.Context, requested string) (protocol.SFTPListResult, error) {
	var out protocol.SFTPListResult
	home := c.Home
	if !protocol.ValidSFTPPath(home) {
		home = "/"
	}
	target := requested
	if target == "" || target == "~" {
		target = home
	} else if strings.HasPrefix(target, "~/") {
		target = path.Join(home, strings.TrimPrefix(target, "~/"))
	} else {
		target = path.Clean(target)
	}
	if !protocol.ValidSFTPPath(target) {
		return out, protocol.Fail("REMOTE_PATH_INVALID", "远端路径须为规范化绝对路径")
	}
	err := c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		if home == "/" && c.Home == "" {
			if rp, e := f.RealPath("."); e == nil && protocol.ValidSFTPPath(path.Clean(rp)) {
				home = path.Clean(rp)
				if requested == "" || requested == "~" {
					target = home
				}
			}
		}
		info, e := f.Stat(target)
		if e != nil {
			return e
		}
		if !info.IsDir() {
			return protocol.Fail("INVALID_ARGUMENT", "目标路径不是目录")
		}
		raw, e := f.ReadDir(target)
		if e != nil {
			return e
		}
		out.Path = target
		out.Home = home
		out.TotalSeen = len(raw)
		if len(raw) > protocol.MaxSFTPListEntries {
			raw = raw[:protocol.MaxSFTPListEntries]
			out.Truncated = true
		}
		entries := make([]protocol.SFTPEntry, 0, len(raw))
		symlinkProbes := 0
		for _, item := range raw {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			name := item.Name()
			if name == "" || name == "." || name == ".." {
				continue
			}
			full := path.Join(target, name)
			mode := item.Mode()
			entry := protocol.SFTPEntry{
				Name:     name,
				Path:     full,
				Size:     item.Size(),
				Mode:     uint32(mode.Perm()),
				ModeText: fmt.Sprintf("%04o", mode.Perm()),
				PermText: mode.String(),
				ModTime:  item.ModTime().UTC(),
			}
			if stat, ok := item.Sys().(*sftp.FileStat); ok && stat != nil {
				entry.UID = stat.UID
				entry.GID = stat.GID
			}
			switch {
			case mode&os.ModeSymlink != 0:
				entry.Type = "symlink"
				if symlinkProbes < maxSymlinkProbesPerList {
					symlinkProbes++
					if linkTarget, le := f.ReadLink(full); le == nil {
						entry.Target = linkTarget
					}
					if resolved, se := f.Stat(full); se != nil {
						entry.TargetType = "broken"
					} else if resolved.IsDir() {
						entry.TargetType = "dir"
					} else if resolved.Mode().IsRegular() {
						entry.TargetType = "file"
						entry.Size = resolved.Size()
					} else {
						entry.TargetType = "other"
					}
				}
			case item.IsDir():
				entry.Type = "dir"
			case mode.IsRegular():
				entry.Type = "file"
			default:
				entry.Type = "other"
			}
			entries = append(entries, entry)
		}
		out.Entries = entries
		return nil
	})
	return out, err
}

func (c *Connection) SFTPMkdir(ctx context.Context, p string) error {
	if !protocol.ValidRemoteFile(p) {
		return protocol.Fail("REMOTE_PATH_INVALID", "目录路径无效")
	}
	return c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		if _, err := f.Lstat(p); err == nil {
			return protocol.Fail("FILE_CONFLICT", "目标路径已存在")
		} else if !isMissing(err) {
			return err
		}
		return f.Mkdir(p)
	})
}

func (c *Connection) SFTPRename(ctx context.Context, oldPath, newPath string) error {
	if !protocol.ValidRemoteFile(oldPath) || !protocol.ValidRemoteFile(newPath) {
		return protocol.Fail("REMOTE_PATH_INVALID", "源路径或目标路径无效")
	}
	if oldPath == newPath {
		return protocol.Fail("INVALID_ARGUMENT", "新旧路径相同")
	}
	return c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		if _, err := f.Lstat(oldPath); err != nil {
			return err
		}
		if _, err := f.Lstat(newPath); err == nil {
			return protocol.Fail("FILE_CONFLICT", "目标路径已存在，不能重命名覆盖")
		} else if !isMissing(err) {
			return err
		}
		return f.Rename(oldPath, newPath)
	})
}

// SFTPRemoveSingle removes a single non-directory entry (including symlinks
// without dereferencing) or an empty directory.
func (c *Connection) SFTPRemoveSingle(ctx context.Context, p string) error {
	if !protocol.ValidRemoteFile(p) {
		return protocol.Fail("REMOTE_PATH_INVALID", "删除路径无效")
	}
	return c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		info, err := f.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return f.Remove(p)
		}
		entries, err := f.ReadDir(p)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			return protocol.Fail("DIR_NOT_EMPTY", "目录非空，当前仅支持删除单个文件或空目录")
		}
		return f.RemoveDirectory(p)
	})
}

// SFTPRemoveRecursive deletes a file, a symlink (without following it), or a
// directory tree bottom-up on an isolated ordinary SFTP channel.
// Note: over SFTP v3 (which lacks dirfd/unlinkat pinning), Lstat checks cannot
// eliminate concurrent remote symlink TOCTOU races; depth is bounded.
func (c *Connection) SFTPRemoveRecursive(ctx context.Context, p string) (int, error) {
	if !protocol.ValidRemoteFile(p) {
		return 0, protocol.Fail("REMOTE_PATH_INVALID", "删除路径无效")
	}
	var removed int
	err := c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		var walk func(cur string, depth int) error
		walk = func(cur string, depth int) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if depth > protocol.MaxSFTPRecursiveDepth {
				return protocol.Fail("QUOTA_EXCEEDED", fmt.Sprintf("目录递归深度超过上限 %d 层，已中止删除", protocol.MaxSFTPRecursiveDepth))
			}
			info, err := f.Lstat(cur)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				if err := f.Remove(cur); err != nil {
					return err
				}
				removed++
				return nil
			}
			entries, err := f.ReadDir(cur)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				name := entry.Name()
				if name == "" || name == "." || name == ".." {
					continue
				}
				if !protocol.ValidSFTPName(name) {
					return protocol.Fail("REMOTE_PATH_INVALID", "远端目录包含非法文件名，已中止递归删除")
				}
				child := path.Join(cur, name)
				if entry.Mode()&os.ModeSymlink != 0 || !entry.IsDir() {
					// Never follow symlinks: unlink the entry directly.
					if err := f.Remove(child); err != nil {
						return err
					}
					removed++
					continue
				}
				if err := walk(child, depth+1); err != nil {
					return err
				}
			}
			if err := f.RemoveDirectory(cur); err != nil {
				return err
			}
			removed++
			return nil
		}
		return walk(p, 0)
	})
	return removed, err
}

func (c *Connection) SFTPChmod(ctx context.Context, p string, mode uint32) error {
	if !protocol.ValidRemoteFile(p) {
		return protocol.Fail("REMOTE_PATH_INVALID", "路径无效")
	}
	if mode&^0777 != 0 {
		return protocol.Fail("INVALID_ARGUMENT", "权限位仅允许 0000–0777，不支持特殊权限位")
	}
	return c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		info, err := f.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return protocol.Fail("INVALID_ARGUMENT", "不支持直接修改符号链接权限")
		}
		return f.Chmod(p, os.FileMode(mode))
	})
}

// IsMissingSFTP reports whether err represents a missing remote file/path.
func IsMissingSFTP(err error) bool { return isMissing(err) }

// SFTPErrorCode extracts the SFTP status code if present.
func SFTPErrorCode(err error) uint32 { return sftpErrorCode(err) }
