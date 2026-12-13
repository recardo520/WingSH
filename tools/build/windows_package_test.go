package main

import (
	"bytes"
	"debug/pe"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tc-hib/winres"
	"wingsh/internal/protocol"
)

func TestWindowsInstallerAndExecutableResources(t *testing.T) {
	if _, err := exec.LookPath("makensis"); err != nil {
		t.Skip("NSIS (makensis) is required to compile the installer")
	}
	if _, err := windowsExtractor(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(source, []byte("package main\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "wingsh-desktop.exe")
	cmd := exec.Command(goBinary(), "build", "-o", app, source)
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build Windows fixture: %v\n%s", err, out)
	}
	fixture, err := os.ReadFile(app)
	if err != nil {
		t.Fatal(err)
	}
	original := &winres.ResourceSet{}
	if err := original.Set(winres.RT_RCDATA, winres.ID(42), 0, []byte("preserved-app-data")); err != nil {
		t.Fatal(err)
	}
	var withResource bytes.Buffer
	if err := original.WriteToEXE(&withResource, bytes.NewReader(fixture)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app, withResource.Bytes(), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"wingsh.exe", "wingsh-privacy-worker.exe"} {
		if err := copyExecutable(app, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"wingsh-desktop.exe", "wingsh.exe", "wingsh-privacy-worker.exe"} {
		path := filepath.Join(dir, name)
		if err := stampWindowsExecutable(path); err != nil {
			t.Fatal(name, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = verifyWindowsExecutable(data, false); err != nil {
			t.Fatal("valid console executable rejected", name, err)
		}
		if err = verifyWindowsExecutable(data, true); err == nil {
			t.Fatal("console executable accepted as a desktop GUI", name)
		}
		exe, err := pe.NewFile(bytes.NewReader(data))
		if err != nil || exe.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
			t.Fatal("invalid Windows x64 executable", name, err)
		}
		exe.Close()
		resources, err := winres.LoadFromEXE(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(resources.Get(winres.RT_RCDATA, winres.ID(42), 0), []byte("preserved-app-data")) {
			t.Fatal("resource stamping lost application data", name)
		}
		icons := 0
		resources.Walk(func(kind, _ winres.Identifier, _ uint16, _ []byte) bool {
			if kind == winres.RT_ICON {
				icons++
			}
			return true
		})
		if icons != 5 || len(resources.Get(winres.RT_GROUP_ICON, winres.ID(1), 0)) == 0 {
			t.Fatal("missing multi-resolution Explorer icon", name, icons)
		}
		manifest := resources.Get(winres.RT_MANIFEST, winres.ID(1), winres.LCIDDefault)
		if !bytes.Contains(manifest, []byte("permonitorv2")) || !bytes.Contains(manifest, []byte("asInvoker")) {
			t.Fatal("missing DPI / execution manifest", name)
		}
		if len(resources.Get(winres.RT_VERSION, winres.ID(1), winres.LCIDDefault)) == 0 {
			t.Fatal("missing Windows file properties", name)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "THIRD_PARTY_NOTICES.txt"), []byte("notices"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := bundleWindows(dir, "amd64"); err != nil {
		t.Fatal(err)
	}
	setup := filepath.Join(dir, "releases", "WingSH-"+protocol.AppVersion+"-windows-x64-Setup.exe")
	data, err := os.ReadFile(setup)
	if err != nil {
		t.Fatal(err)
	}
	resources, err := winres.LoadFromEXE(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if resources.Count() == 0 {
		t.Fatal("installer has no Windows resources")
	}
	// A missing component must fail without publishing a replacement installer.
	if err := os.Remove(filepath.Join(dir, "wingsh-privacy-worker.exe")); err != nil {
		t.Fatal(err)
	}
	if err := bundleWindows(dir, "amd64"); err == nil {
		t.Fatal("incomplete release reported as packaged")
	}
	current, err := os.ReadFile(setup)
	if err != nil || !bytes.Equal(current, data) {
		t.Fatal("failed packaging changed the published installer", err)
	}
	if err := bundleWindows(dir, "386"); err == nil || !strings.Contains(err.Error(), "architecture") {
		t.Fatal("unsupported architecture was not rejected", err)
	}
}
