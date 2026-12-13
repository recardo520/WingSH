package sftptransfer

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/pkg/sftp"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func buildRemoteConflict(client *sftp.Client, targetPath string, info os.FileInfo, hasPosixRename bool) protocol.SFTPTransferConflict {
	mt := info.ModTime().UTC()
	existingType := "file"
	symlinkTarget := ""
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		existingType = "symlink"
		if link, err := client.ReadLink(targetPath); err == nil {
			symlinkTarget = link
		}
	case info.IsDir():
		existingType = "dir"
	case !info.Mode().IsRegular():
		existingType = "other"
	}
	return protocol.SFTPTransferConflict{
		TargetPath:          targetPath,
		ExistingSize:        info.Size(),
		ExistingModTime:     &mt,
		ExistingMode:        fmt.Sprintf("%04o", info.Mode().Perm()),
		ExistingType:        existingType,
		SymlinkTarget:       symlinkTarget,
		SupportsPosixRename: hasPosixRename,
	}
}

func buildLocalConflict(targetPath string, info os.FileInfo) protocol.SFTPTransferConflict {
	mt := info.ModTime().UTC()
	existingType := "file"
	if info.Mode()&os.ModeSymlink != 0 {
		existingType = "symlink"
	} else if info.IsDir() {
		existingType = "dir"
	} else if !info.Mode().IsRegular() {
		existingType = "other"
	}
	return protocol.SFTPTransferConflict{
		TargetPath:          targetPath,
		ExistingSize:        info.Size(),
		ExistingModTime:     &mt,
		ExistingMode:        fmt.Sprintf("%04o", info.Mode().Perm()),
		ExistingType:        existingType,
		SupportsPosixRename: true,
	}
}

// conservativeNewFileMode derives permissions for a newly created file without
// widening access beyond the source file or granting group/other write or
// special bits. When POSIX permissions are unavailable (e.g. Windows upload
// source or zero remote mode), it falls back conservatively to 0600.
func conservativeNewFileMode(srcPerm os.FileMode, hasPosixSource bool) os.FileMode {
	if !hasPosixSource {
		return 0600
	}
	mode := srcPerm.Perm() & 0755
	if mode == 0 {
		return 0600
	}
	return mode
}

func remoteCommitNoClobber(client *sftp.Client, tmpPath, targetPath string, hasHardlink bool) (bool, error) {
	if hasHardlink {
		err := client.Link(tmpPath, targetPath)
		if err == nil {
			_ = client.Remove(tmpPath)
			return false, nil
		}
		if _, se := client.Lstat(targetPath); se == nil {
			return true, nil
		}
		if sshconn.SFTPErrorCode(err) != 8 { // not SSH_FX_OP_UNSUPPORTED
			return false, err
		}
	}
	if _, se := client.Lstat(targetPath); se == nil {
		return true, nil
	} else if !sshconn.IsMissingSFTP(se) {
		return false, se
	}
	if err := client.Rename(tmpPath, targetPath); err != nil {
		if _, se := client.Lstat(targetPath); se == nil {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

func remoteCommitRename(client *sftp.Client, tmpPath, targetPath string, hasHardlink bool) (string, error) {
	dir := path.Dir(targetPath)
	base := path.Base(targetPath)
	for i := 0; i <= sftpMaxRenameAttempts; i++ {
		name := base
		if i > 0 {
			name = nextRenameName(base, i)
		}
		candidate := path.Join(dir, name)
		existed, err := remoteCommitNoClobber(client, tmpPath, candidate, hasHardlink)
		if err != nil {
			return "", err
		}
		if !existed {
			return candidate, nil
		}
	}
	return "", protocol.Fail("FILE_CONFLICT", "自动重命名尝试次数超限，请手动修改文件名")
}

func (c *Manager) localCommitNoClobber(tmpPath, targetPath string) (bool, error) {
	linkFn := c.options.Load().LocalLinkFn
	if linkFn == nil {
		linkFn = os.Link
	}
	err := linkFn(tmpPath, targetPath)
	if err == nil {
		_ = os.Remove(tmpPath)
		return false, nil
	}
	if errors.Is(err, os.ErrExist) {
		return true, nil
	}
	// Never degrade to Lstat + os.Rename (which can silently overwrite a file
	// created concurrently). Try the platform's atomic no-clobber rename; if
	// unsupported, fail explicitly rather than risking silent overwrite.
	noClobberFn := c.options.Load().LocalNoClobberFn
	if noClobberFn == nil {
		noClobberFn = localAtomicNoClobberRename
	}
	existed, atomicErr := noClobberFn(tmpPath, targetPath)
	if existed || atomicErr == nil {
		return existed, nil
	}
	return false, protocol.Fail("CAPABILITY_UNSUPPORTED", "目标文件系统不支持原子不覆盖提交，为防止并发覆盖已中止: "+atomicErr.Error())
}

func (c *Manager) localCommitRename(tmpPath, targetPath string) (string, error) {
	dir := filepath.Dir(targetPath)
	base := filepath.Base(targetPath)
	for i := 0; i <= sftpMaxRenameAttempts; i++ {
		name := base
		if i > 0 {
			name = nextRenameName(base, i)
		}
		candidate := filepath.Join(dir, name)
		existed, err := c.localCommitNoClobber(tmpPath, candidate)
		if err != nil {
			return "", err
		}
		if !existed {
			return candidate, nil
		}
	}
	return "", protocol.Fail("FILE_CONFLICT", "本地自动重命名尝试次数超限")
}

func nextRenameName(base string, n int) string {
	ext := path.Ext(base)
	// Treat dotfiles like ".bashrc" as having no extension.
	if ext == base || ext == "." {
		ext = ""
	}
	stem := strings.TrimSuffix(base, ext)
	return fmt.Sprintf("%s (%d)%s", stem, n, ext)
}

func validateLocalFileName(name string) error {
	return validateLocalSegment(name, runtime.GOOS == "windows")
}
