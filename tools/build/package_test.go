package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPortablePackagesKeepReleaseComponentsTogether(t *testing.T) {
	for _, goos := range []string{"linux"} {
		t.Run(goos, func(t *testing.T) {
			dir := t.TempDir()
			suffix := ""
			for _, name := range []string{"wingsh-desktop", "wingsh", "wingsh-privacy-worker"} {
				if err := os.WriteFile(filepath.Join(dir, name+suffix), []byte(name+"-same-build"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "THIRD_PARTY_NOTICES.txt"), []byte("notices"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := bundlePortable(dir, goos, "amd64"); err != nil {
				t.Fatal(err)
			}
			files := map[string][]byte{}
			prefix := "WingSH-" + goos + "-amd64/"
			file, err := os.Open(filepath.Join(dir, "WingSH-linux-amd64.tar.gz"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			gz, err := gzip.NewReader(file)
			if err != nil {
				t.Fatal(err)
			}
			defer gz.Close()
			archive := tar.NewReader(gz)
			for {
				entry, err := archive.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				files[entry.Name], err = io.ReadAll(archive)
				if err != nil {
					t.Fatal(err)
				}
				if (strings.HasSuffix(entry.Name, "wingsh-desktop") || strings.HasSuffix(entry.Name, "install.sh")) && entry.Mode&0111 == 0 {
					t.Fatal("lost execute permissions", entry.Name)
				}
			}
			if !bytes.Contains(files[prefix+"install.sh"], []byte("[Desktop Entry]")) {
				t.Fatal("missing desktop launcher installer")
			}
			for _, name := range []string{"wingsh-desktop", "wingsh", "wingsh-privacy-worker"} {
				if string(files[prefix+name+suffix]) != name+"-same-build" {
					t.Fatal("missing or altered release component", name)
				}
			}
		})
	}
	if flags := desktopLinkerFlags("windows", "-X pkg.Build=fixture"); !strings.Contains(flags, "-H=windowsgui") || !strings.Contains(flags, "-X pkg.Build=fixture") {
		t.Fatal("Windows desktop must preserve build identity and use GUI subsystem", flags)
	}
}

func TestLinuxInstallerUsesUserDirectoryAndPreservesFailedUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX installer")
	}
	source := t.TempDir()
	for _, name := range []string{"wingsh-desktop", "wingsh", "wingsh-privacy-worker", "wingsh.png", "THIRD_PARTY_NOTICES.txt"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte("complete-build"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(source, "install.sh")
	if err := os.WriteFile(script, linuxInstaller, 0755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(t.TempDir(), "用户 data % $ ` quotes \" \\")
	run := func() ([]byte, error) {
		cmd := exec.Command("sh", script)
		cmd.Env = append(os.Environ(), "XDG_DATA_HOME="+data)
		return cmd.CombinedOutput()
	}
	for range 2 {
		if out, err := run(); err != nil {
			t.Fatalf("install/update failed: %v\n%s", err, out)
		}
	}
	launcher, err := os.ReadFile(filepath.Join(data, "applications", "io.wingsh.desktop.desktop"))
	if err != nil || !bytes.Contains(launcher, []byte("Terminal=false")) || !bytes.Contains(launcher, []byte("Exec=\"")) {
		t.Fatal("invalid desktop launcher", string(launcher), err)
	}
	if err = os.Remove(filepath.Join(source, "wingsh-privacy-worker")); err != nil {
		t.Fatal(err)
	}
	if _, err = run(); err == nil {
		t.Fatal("reported incomplete package as installed")
	}
	for _, name := range []string{"wingsh-desktop", "wingsh", "wingsh-privacy-worker"} {
		data, err := os.ReadFile(filepath.Join(data, "wingsh", name))
		if err != nil || string(data) != "complete-build" {
			t.Fatal("failed update changed installed build", name, err)
		}
	}
}
