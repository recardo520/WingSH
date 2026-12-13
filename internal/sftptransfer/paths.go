package sftptransfer

import (
	"os"
	"path"
	"slices"
	"strings"
	"wingsh/internal/protocol"
)

func conservativeNewDirMode(srcPerm os.FileMode, hasPosixSource bool) os.FileMode {
	if !hasPosixSource {
		return 0700
	}
	return (srcPerm.Perm() & 0755) | 0700
}

func isSingleSegment(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

func validateLocalSegment(name string, enforceWindows bool) error {
	if !protocol.ValidSFTPName(name) {
		return protocol.Fail("INVALID_ARGUMENT", "文件名包含非法字符")
	}
	if enforceWindows {
		if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
			return protocol.Fail("INVALID_ARGUMENT", "Windows 文件名不能以空格或点结尾")
		}
		if strings.ContainsAny(name, `<>:"|?*`) {
			return protocol.Fail("INVALID_ARGUMENT", "Windows 文件名包含非法字符")
		}
		stem, _, _ := strings.Cut(name, ".")
		stem = strings.ToUpper(stem)
		if slices.Contains(windowsReservedNames, stem) {
			return protocol.Fail("INVALID_ARGUMENT", "文件名与 Windows 保留设备名冲突")
		}
	}
	return nil
}

// openNoSymlinkRootDir opens and pins an *os.Root for dirPath after verifying
// dirPath itself is a real non-symlink directory and that the opened root handle
// matches the exact inode observed by os.Lstat.
func openNoSymlinkRootDir(dirPath string) (*os.Root, error) {
	linfo, err := os.Lstat(dirPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, protocol.Fail("NOT_FOUND", "本地目录不存在")
		}
		return nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.IsDir() {
		return nil, protocol.Fail("INVALID_ARGUMENT", "本地路径必须为已存在的真实目录（不支持符号链接或普通文件）")
	}
	root, err := os.OpenRoot(dirPath)
	if err != nil {
		return nil, err
	}
	rinfo, serr := root.Stat(".")
	if serr != nil {
		_ = root.Close()
		return nil, serr
	}
	if !os.SameFile(linfo, rinfo) || !rinfo.IsDir() {
		_ = root.Close()
		return nil, protocol.Fail("FILE_CONFLICT", "本地目录在打开前发生变化或被替换为符号链接")
	}
	return root, nil
}

// openVerifiedSubRoot opens a direct child directory strictly inside parent
// without following any external or internal relative symlink.
func openVerifiedSubRoot(parent *os.Root, seg string, expected os.FileInfo) (*os.Root, error) {
	if !isSingleSegment(seg) {
		return nil, protocol.Fail("INVALID_ARGUMENT", "目录名非法: "+seg)
	}
	if expected == nil {
		linfo, err := parent.Lstat(seg)
		if err != nil {
			return nil, err
		}
		expected = linfo
	}
	if expected.Mode()&os.ModeSymlink != 0 || !expected.IsDir() {
		return nil, protocol.Fail("INVALID_ARGUMENT", "本地路径包含符号链接或非目录，拒绝继续访问: "+seg)
	}
	child, err := parent.OpenRoot(seg)
	if err != nil {
		return nil, err
	}
	cinfo, serr := child.Stat(".")
	if serr != nil {
		_ = child.Close()
		return nil, serr
	}
	if !os.SameFile(expected, cinfo) || !cinfo.IsDir() {
		_ = child.Close()
		return nil, protocol.Fail("INVALID_ARGUMENT", "本地子目录在打开前发生变化或被替换为符号链接: "+seg)
	}
	return child, nil
}

// openNoSymlinkSubRoot traverses relPosix segment-by-segment inside root,
// rejecting both external and internal relative symlinks, and returns a pinned
// *os.Root for the final directory along with a cleanup func.
func openNoSymlinkSubRoot(root *os.Root, relPosix string) (*os.Root, func(), error) {
	if relPosix == "" || relPosix == "." {
		return root, func() {}, nil
	}
	cur := root
	for _, seg := range strings.Split(relPosix, "/") {
		if seg == "" || seg == "." {
			continue
		}
		next, err := openVerifiedSubRoot(cur, seg, nil)
		if cur != root {
			_ = cur.Close()
		}
		if err != nil {
			return nil, nil, err
		}
		cur = next
	}
	if cur == root {
		return root, func() {}, nil
	}
	return cur, func() { _ = cur.Close() }, nil
}

// ensureAndOpenSubRoot creates folderName directly under parent if missing, or
// verifies the existing entry is a real non-symlink directory, and returns a
// pinned *os.Root for that child directory.
func ensureAndOpenSubRoot(parent *os.Root, folderName string, mode os.FileMode) (*os.Root, error) {
	if !isSingleSegment(folderName) {
		return nil, protocol.Fail("INVALID_ARGUMENT", "本地目标目录名非法: "+folderName)
	}
	info, err := parent.Lstat(folderName)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, protocol.Fail("INVALID_ARGUMENT", "本地目标路径已存在且为符号链接或非目录，拒绝写入: "+folderName)
		}
	} else if os.IsNotExist(err) {
		if mkErr := parent.Mkdir(folderName, mode); mkErr != nil && !os.IsExist(mkErr) {
			return nil, mkErr
		}
		info, err = parent.Lstat(folderName)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, protocol.Fail("INVALID_ARGUMENT", "本地目标路径在创建后变为符号链接或非目录，拒绝写入: "+folderName)
		}
	} else {
		return nil, err
	}
	return openVerifiedSubRoot(parent, folderName, info)
}

// openNoSymlinkRegularInRoot opens a regular file strictly inside root without
// following any ancestor or leaf symlink (neither external nor in-root relative).
func openNoSymlinkRegularInRoot(root *os.Root, relPosix string) (*os.File, os.FileInfo, error) {
	parentRel := path.Dir(relPosix)
	if parentRel == "." {
		parentRel = ""
	}
	base := path.Base(relPosix)
	if !isSingleSegment(base) {
		return nil, nil, protocol.Fail("INVALID_ARGUMENT", "本地文件名非法: "+relPosix)
	}
	leafRoot, closeLeaf, err := openNoSymlinkSubRoot(root, parentRel)
	if err != nil {
		return nil, nil, err
	}
	defer closeLeaf()

	linfo, err := leafRoot.Lstat(base)
	if err != nil {
		return nil, nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return nil, nil, protocol.Fail("INVALID_ARGUMENT", "本地源已变为符号链接或不再是普通文件")
	}
	f, err := leafRoot.Open(base)
	if err != nil {
		return nil, nil, err
	}
	finfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !os.SameFile(linfo, finfo) || !finfo.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, protocol.Fail("FILE_CONFLICT", "本地源文件在读取前发生变化或不再是普通文件")
	}
	return f, finfo, nil
}
