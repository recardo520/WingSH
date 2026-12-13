package privacymodel

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"wingsh/internal/redact"
)

func validPath(name string) bool { return fs.ValidPath(name) && !strings.ContainsAny(name, "\\:\x00") }
func (m *Manager) install() error {
	parent := filepath.Dir(m.dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	root, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer root.Close()
	cache := m.dir + ".downloads"
	if err = os.MkdirAll(cache, 0700); err != nil {
		return err
	}
	// Only public model data is downloaded. Native code ships with the app.
	for i, a := range m.plan.Assets {
		if err = m.ctx.Err(); err != nil {
			return err
		}
		m.detail(fmt.Sprintf("文件 %d/%d：%s", i+1, len(m.plan.Assets), a.Path))
		if _, err := m.reuseInstalled(cache, a); err != nil {
			return err
		}
		file, err := m.cachedDownload(cache, a)
		if err != nil {
			return err
		}
		if err = extract(root, file, a); err != nil {
			return fmt.Errorf("解压 %s 失败：%w", a.Path, err)
		}
	}
	m.mu.Lock()
	m.status.State = "verifying"
	m.status.Detail = "正在校验安装文件并加载模型"
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		m.status.Detail = "正在校验模型；首次运行需在本机转换并编译 CoreML"
	}
	m.mu.Unlock()
	// The staging tree is complete before it replaces a previous installation.
	// Keep a failed replacement recoverable; never mutate the live tree in place.
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
	case <-m.ctx.Done():
		return m.ctx.Err()
	}
	// Requests may have used the previous install while downloads were staged.
	// Reap that process under the same gate before publishing replacement data.
	m.stop()
	if err = os.RemoveAll(m.cacheDir); err != nil {
		return err
	}
	backup := m.dir + ".previous"
	if err = os.RemoveAll(backup); err != nil {
		return err
	}
	hadOld := false
	if _, err = os.Lstat(m.dir); err == nil {
		if err = os.Rename(m.dir, backup); err != nil {
			return err
		}
		hadOld = true
	} else if !os.IsNotExist(err) {
		return err
	}
	if err = os.Rename(stage, m.dir); err != nil {
		if hadOld {
			if restore := os.Rename(backup, m.dir); restore != nil {
				return fmt.Errorf("install replacement and restore failed: %w", restore)
			}
		}
		return err
	}
	// Validate and load the published tree once. Preserve the previous install
	// until this succeeds so integrity/load failure is recoverable atomically.
	_, err = m.bounded(m.ctx, m.startupTimeout, func(ctx context.Context) ([]redact.Span, error) { return nil, m.launch(ctx) })
	if err == nil {
		_, err = m.bounded(m.ctx, m.timeout, func(ctx context.Context) ([]redact.Span, error) { return m.exchange(ctx, nil) })
	}
	if err != nil {
		if removeErr := os.RemoveAll(m.dir); removeErr != nil {
			return fmt.Errorf("failed install cleanup: %w", removeErr)
		}
		if hadOld {
			if restoreErr := os.Rename(backup, m.dir); restoreErr != nil {
				return fmt.Errorf("failed install restore: %w", restoreErr)
			}
		}
		return err
	}
	if hadOld {
		if err = os.RemoveAll(backup); err != nil {
			return err
		}
	}
	// Keep verified downloads after failure, but do not retain a second full
	// copy after a successful installation.
	return os.RemoveAll(cache)
}

type progress struct{ m *Manager }

func (p progress) Write(b []byte) (int, error) {
	p.m.mu.Lock()
	p.m.status.DownloadedBytes += int64(len(b))
	p.m.mu.Unlock()
	return len(b), nil
}
func writeFile(root *os.Root, name string, mode fs.FileMode, size int64, src io.Reader) error {
	if !validPath(name) || size < 0 {
		return fmt.Errorf("unsafe archive entry")
	}
	if err := root.MkdirAll(path.Dir(name), 0700); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(src, size+1))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("archive size mismatch")
	}
	return nil
}
func extract(root *os.Root, file string, a asset) error {
	if a.Kind == "file" {
		src, err := os.Open(file)
		if err != nil {
			return err
		}
		defer src.Close()
		return writeFile(root, a.Path, 0600, a.Size, src)
	}
	if a.Kind == "tar" {
		src, err := os.Open(file)
		if err != nil {
			return err
		}
		defer src.Close()
		gz, err := gzip.NewReader(src)
		if err != nil {
			return err
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		var links []*tar.Header
		for {
			entry, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			name := strings.TrimSuffix(entry.Name, "/")
			if !validPath(name) {
				return fmt.Errorf("unsafe runtime path")
			}
			switch entry.Typeflag {
			case tar.TypeDir:
				err = root.MkdirAll(name, 0700)
			case tar.TypeReg:
				mode := fs.FileMode(0600)
				if entry.Mode&0111 != 0 {
					mode = 0700
				}
				err = writeFile(root, name, mode, entry.Size, tr)
			case tar.TypeSymlink:
				copy := *entry
				links = append(links, &copy)
			default:
				return fmt.Errorf("unsupported runtime archive entry")
			}
			if err != nil {
				return err
			}
		}
		// Links are created last so no file extraction can follow a link.
		for _, entry := range links {
			target := path.Clean(path.Join(path.Dir(entry.Name), entry.Linkname))
			if !validPath(target) || path.IsAbs(entry.Linkname) || strings.Contains(entry.Linkname, "\\") {
				return fmt.Errorf("unsafe runtime link")
			}
			if err := root.Symlink(entry.Linkname, entry.Name); err != nil {
				return err
			}
		}
		return nil
	}
	if a.Kind == "wheel" {
		zr, err := zip.OpenReader(file)
		if err != nil {
			return err
		}
		defer zr.Close()
		for _, entry := range zr.File {
			if entry.FileInfo().IsDir() {
				continue
			}
			if entry.Mode()&fs.ModeType != 0 || !validPath(entry.Name) {
				return fmt.Errorf("unsafe wheel entry")
			}
			src, err := entry.Open()
			if err != nil {
				return err
			}
			err = writeFile(root, "packages/"+entry.Name, 0600, int64(entry.UncompressedSize64), src)
			src.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("unknown asset type")
}
func (m *Manager) verify(ctx context.Context, dir string) error {
	stat, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !stat.IsDir() || stat.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("invalid installation root")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	expected := make(map[string]installedFile, len(m.plan.Files)+1)
	for _, f := range m.plan.Files {
		if !validPath(f.Path) {
			return fmt.Errorf("invalid manifest path")
		}
		expected[f.Path] = f
	}
	for _, f := range expected {
		if err = ctx.Err(); err != nil {
			return err
		}
		stat, err := root.Lstat(f.Path)
		if err != nil {
			return err
		}
		if f.Link != "" {
			if stat.Mode()&fs.ModeSymlink == 0 {
				return fmt.Errorf("expected symlink")
			}
			target, err := root.Readlink(f.Path)
			if err != nil || target != f.Link {
				return fmt.Errorf("link integrity mismatch")
			}
			continue
		}
		if !stat.Mode().IsRegular() || stat.Size() != f.Size {
			return fmt.Errorf("file integrity mismatch")
		}
		in, err := root.Open(f.Path)
		if err != nil {
			return err
		}
		sha, n, err := hashFile(in)
		in.Close()
		if err != nil {
			return err
		}
		if sha != f.SHA256 || n != f.Size {
			return fmt.Errorf("file integrity mismatch")
		}
	}
	// Unexpected executable modules must not shadow pinned dependencies.
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.IsDir() {
			if _, ok := expected[name]; !ok {
				return fmt.Errorf("unexpected installation file")
			}
		}
		return nil
	})
}
