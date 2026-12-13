package sshconn

import (
	"context"
	"io"
	"os"
	"path"
	"strings"

	"github.com/pkg/sftp"
	"wingsh/internal/protocol"
)

func (c *Connection) ReadTextFile(ctx context.Context, name string) (FileSnapshot, error) {
	if !protocol.ValidRemoteFile(name) {
		return FileSnapshot{}, protocol.Fail("REMOTE_PATH_INVALID", "文件路径须为规范化绝对路径")
	}
	return c.readFileSFTP(ctx, name, protocol.MaxTextFileBytes)
}

// SFTP v3 has no descriptor-relative open or O_NOFOLLOW. These checks detect
// ordinary substitutions but cannot eliminate adversarial remote path races.
func (c *Connection) checkedReadPath(f *sftp.Client, name string) (string, error) {
	parts := strings.Split(strings.TrimPrefix(name, "/"), "/")
	dir := "/"
	root, err := f.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !root.IsDir() || root.Mode()&os.ModeSymlink != 0 {
		return "", protocol.Fail("REMOTE_PATH_INVALID", "远端根目录类型无效")
	}
	if root.Mode().Perm()&0002 != 0 && root.Mode()&os.ModeSticky == 0 {
		return "", protocol.Fail("PERMISSION_DENIED", "远端根目录权限不可信")
	}
	for i, part := range parts[:len(parts)-1] {
		dir = path.Join(dir, part)
		st, err := f.Lstat(dir)
		if err != nil {
			return "", err
		}
		if st.Mode()&os.ModeSymlink != 0 && i == 0 && strings.HasPrefix(c.Platform, "darwin/") {
			switch part {
			case "tmp", "var", "etc":
				attrs, ok := st.Sys().(*sftp.FileStat)
				if !ok || attrs.UID != 0 {
					return "", protocol.Fail("REMOTE_PATH_INVALID", "macOS 系统目录链接的属主无效")
				}
				target, err := f.ReadLink(dir)
				if err != nil {
					return "", err
				}
				if target != "private/"+part && target != "/private/"+part {
					return "", protocol.Fail("REMOTE_PATH_INVALID", "macOS 系统目录链接目标无效")
				}
				private, err := f.Lstat("/private")
				if err != nil {
					return "", err
				}
				owner, ok := private.Sys().(*sftp.FileStat)
				if !ok || owner.UID != 0 || !private.IsDir() || private.Mode()&os.ModeSymlink != 0 {
					return "", protocol.Fail("REMOTE_PATH_INVALID", "macOS private 目录无效")
				}
				if private.Mode().Perm()&0002 != 0 && private.Mode()&os.ModeSticky == 0 {
					return "", protocol.Fail("PERMISSION_DENIED", "macOS private 目录权限不可信")
				}
				dir = "/private/" + part
				st, err = f.Lstat(dir)
				if err != nil {
					return "", err
				}
			}
		}
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", protocol.Fail("REMOTE_PATH_INVALID", "读取路径的父目录必须为真实目录")
		}
		if st.Mode().Perm()&0002 != 0 && st.Mode()&os.ModeSticky == 0 {
			return "", protocol.Fail("PERMISSION_DENIED", "拒绝通过全局可写且无 sticky-bit 的父目录读取配置")
		}
	}
	return path.Join(dir, parts[len(parts)-1]), nil
}

func sameSFTPReadFile(a, b os.FileInfo) bool {
	if a.Mode() != b.Mode() || a.Size() != b.Size() || !a.ModTime().Equal(b.ModTime()) {
		return false
	}
	x, xok := a.Sys().(*sftp.FileStat)
	y, yok := b.Sys().(*sftp.FileStat)
	return xok && yok && x.UID == y.UID && x.GID == y.GID
}

func (c *Connection) readFileSFTP(ctx context.Context, name string, limit int) (FileSnapshot, error) {
	var result FileSnapshot
	err := c.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		resolved, err := c.checkedReadPath(f, name)
		if err != nil {
			if isMissing(err) || os.IsNotExist(err) {
				return nil
			}
			return err
		}
		initial, err := f.Lstat(resolved)
		if err != nil {
			if isMissing(err) || os.IsNotExist(err) {
				return nil
			}
			return err
		}
		check := func(st os.FileInfo) error {
			if !st.Mode().IsRegular() {
				return protocol.Fail("REMOTE_PATH_INVALID", "只支持读取真实普通文件，符号链接和特殊文件不可读取")
			}
			if st.Size() < 0 || st.Size() > int64(limit) {
				return protocol.Fail("QUOTA_EXCEEDED", "远端文件超出读取大小上限")
			}
			return nil
		}
		if err := check(initial); err != nil {
			return err
		}
		file, err := f.Open(resolved)
		if err != nil {
			return err
		}
		defer file.Close()
		before, err := file.Stat()
		if err != nil {
			return err
		}
		if err := check(before); err != nil {
			return err
		}
		if !sameSFTPReadFile(initial, before) {
			return protocol.Fail("FILE_CONFLICT", "文件在打开期间已变化，请重新读取")
		}
		data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
		if err != nil {
			return err
		}
		if len(data) > limit {
			return protocol.Fail("QUOTA_EXCEEDED", "远端文件超出读取大小上限")
		}
		after, err := file.Stat()
		if err != nil {
			return err
		}
		latest, err := f.Lstat(resolved)
		if err != nil {
			return err
		}
		checked, err := c.checkedReadPath(f, name)
		if err != nil {
			return err
		}
		if checked != resolved || !sameSFTPReadFile(before, after) || !sameSFTPReadFile(after, latest) || int64(len(data)) != before.Size() {
			return protocol.Fail("FILE_CONFLICT", "文件在读取期间已变化，请重新读取")
		}
		if err := file.Close(); err != nil {
			return err
		}
		result = FileSnapshot{Data: data, Exists: true, Mode: uint32(after.Mode().Perm()), SHA256: fileSHA(data)}
		return nil
	})
	return result, err
}
