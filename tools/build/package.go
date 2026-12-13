package main

import (
	"archive/tar"
	"compress/gzip"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	iconassets "wingsh/assets/icon"
)

//go:embed install-linux.sh
var linuxInstaller []byte

// Keep the desktop, CLI and verified model worker together: their build IDs and
// worker hash are a single release contract on every operating system.
func bundlePortable(binDir, goos, arch string) error {
	if goos != "linux" {
		return fmt.Errorf("unsupported portable package platform: %s", goos)
	}
	stage, err := os.MkdirTemp(binDir, ".wingsh-package-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, name := range []string{"wingsh-desktop", "wingsh", "wingsh-privacy-worker"} {
		if err := copyExecutable(filepath.Join(binDir, name), filepath.Join(stage, name)); err != nil {
			return err
		}
	}
	notices, err := os.ReadFile(filepath.Join(binDir, "THIRD_PARTY_NOTICES.txt"))
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, "THIRD_PARTY_NOTICES.txt"), notices, 0644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, "wingsh.png"), iconassets.AppIconPNG, 0644); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, "install.sh"), linuxInstaller, 0755); err != nil {
		return err
	}
	name := "WingSH-" + goos + "-" + arch
	archive, err := os.CreateTemp(binDir, ".wingsh-archive-")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	compressed := gzip.NewWriter(archive)
	writer := tar.NewWriter(compressed)
	err = fs.WalkDir(os.DirFS(stage), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = name + "/" + filepath.ToSlash(path)
		if err = writer.WriteHeader(header); err != nil {
			return err
		}
		return copyPackageFile(writer, filepath.Join(stage, path))
	})
	err = errors.Join(err, writer.Close(), compressed.Close(), archive.Close())
	if err != nil {
		return err
	}
	return os.Rename(archive.Name(), filepath.Join(binDir, name+".tar.gz"))
}

func copyPackageFile(dst io.Writer, path string) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return errors.Join(err, src.Close())
}
