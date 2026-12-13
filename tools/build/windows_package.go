package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
	"golang.org/x/image/draw"
	iconassets "wingsh/assets/icon"
	"wingsh/internal/protocol"
)

//go:embed install-windows.nsi
var windowsInstaller []byte

// Windows shell and NSIS use the same multi-resolution, alpha-channel icon.
// DIB entries also support the installer stub's small-icon replacement.
func windowsIcon() ([]byte, error) {
	source, err := png.Decode(bytes.NewReader(iconassets.AppIconPNG))
	if err != nil {
		return nil, err
	}
	sizes := []int{16, 32, 48, 64, 256}
	result := make([]byte, 6+16*len(sizes))
	binary.LittleEndian.PutUint16(result[2:], 1)
	binary.LittleEndian.PutUint16(result[4:], uint16(len(sizes)))
	for i, size := range sizes {
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		draw.CatmullRom.Scale(img, img.Bounds(), source, source.Bounds(), draw.Src, nil)
		maskStride := (size + 31) / 32 * 4
		pixels := size * size * 4
		dib := make([]byte, 40+pixels+maskStride*size)
		binary.LittleEndian.PutUint32(dib, 40)
		binary.LittleEndian.PutUint32(dib[4:], uint32(size))
		binary.LittleEndian.PutUint32(dib[8:], uint32(size*2)) // XOR bitmap + AND mask
		binary.LittleEndian.PutUint16(dib[12:], 1)
		binary.LittleEndian.PutUint16(dib[14:], 32)
		binary.LittleEndian.PutUint32(dib[20:], uint32(pixels))
		for y := range size {
			for x := range size {
				c := img.NRGBAAt(x, size-1-y)
				offset := 40 + (y*size+x)*4
				copy(dib[offset:], []byte{c.B, c.G, c.R, c.A})
				if c.A == 0 {
					dib[40+pixels+y*maskStride+x/8] |= 1 << (7 - uint(x%8))
				}
			}
		}
		entry := result[6+i*16:][:16]
		entry[0], entry[1] = byte(size%256), byte(size%256)
		binary.LittleEndian.PutUint16(entry[4:], 1)
		binary.LittleEndian.PutUint16(entry[6:], 32)
		binary.LittleEndian.PutUint32(entry[8:], uint32(len(dib)))
		binary.LittleEndian.PutUint32(entry[12:], uint32(len(result)))
		result = append(result, dib...)
	}
	return result, nil
}

func stampWindowsExecutable(path string) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	resources, err := winres.LoadFromEXE(src)
	if err != nil && !errors.Is(err, winres.ErrNoResources) {
		return err
	}
	ico, err := windowsIcon()
	if err != nil {
		return err
	}
	icon, err := winres.LoadICO(bytes.NewReader(ico))
	if err != nil {
		return err
	}
	if err = resources.SetIcon(winres.ID(1), icon); err != nil {
		return err
	}
	parts := strings.Split(protocol.AppVersion, ".")
	if len(parts) != 3 {
		return fmt.Errorf("invalid Windows product version: %s", protocol.AppVersion)
	}
	info := version.Info{Type: version.App}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return err
		}
		info.FileVersion[i], info.ProductVersion[i] = uint16(n), uint16(n)
	}
	for key, value := range map[string]string{
		version.ProductName: "WingSH", version.FileDescription: "WingSH",
		version.FileVersion: protocol.AppVersion, version.ProductVersion: protocol.AppVersion,
		version.OriginalFilename: filepath.Base(path),
	} {
		if err = info.Set(version.LangDefault, key, value); err != nil {
			return err
		}
	}
	resources.SetVersionInfo(info)
	// Preserve an existing Wails manifest if the linker already supplied one.
	hasManifest := false
	resources.Walk(func(kind, _ winres.Identifier, _ uint16, _ []byte) bool {
		hasManifest = hasManifest || kind == winres.RT_MANIFEST
		return true
	})
	if !hasManifest {
		resources.SetManifest(winres.AppManifest{
			Description: "WingSH", Compatibility: winres.Win10AndAbove,
			ExecutionLevel: winres.AsInvoker, DPIAwareness: winres.DPIPerMonitorV2, LongPathAware: true,
		})
	}
	stamped, err := os.CreateTemp(filepath.Dir(path), ".wingsh-resource-*.exe")
	if err != nil {
		return err
	}
	defer os.Remove(stamped.Name())
	err = resources.WriteToEXE(stamped, src)
	err = errors.Join(err, stamped.Chmod(0755), stamped.Close(), src.Close())
	if err != nil {
		return err
	}
	return os.Rename(stamped.Name(), path)
}

func bundleWindows(binDir, arch string) error {
	if arch != "amd64" {
		return fmt.Errorf("unsupported Windows installer architecture: %s", arch)
	}
	compiler, err := exec.LookPath("makensis")
	if err != nil {
		return fmt.Errorf("Windows installer requires NSIS (makensis): %w", err)
	}
	extractor, err := windowsExtractor()
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(binDir, ".wingsh-installer-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	stage, err = filepath.Abs(stage)
	if err != nil {
		return err
	}
	for _, name := range []string{"wingsh-desktop.exe", "wingsh.exe", "wingsh-privacy-worker.exe", "THIRD_PARTY_NOTICES.txt"} {
		if err = copyExecutable(filepath.Join(binDir, name), filepath.Join(stage, name)); err != nil {
			return err
		}
	}
	icon, err := windowsIcon()
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(stage, "wingsh.ico"), icon, 0644); err != nil {
		return err
	}
	script := filepath.Join(stage, "install.nsi")
	if err = os.WriteFile(script, windowsInstaller, 0644); err != nil {
		return err
	}
	name := "WingSH-" + protocol.AppVersion + "-windows-x64-Setup.exe"
	output := filepath.Join(stage, name)
	prefix := "-"
	if runtime.GOOS == "windows" {
		prefix = "/"
	}
	// Definitions are quoted by the NSIS script, not by a shell.
	escape := func(value string) string {
		return strings.NewReplacer("$", "$$", "\"", "$\\\"").Replace(value)
	}
	cmd := exec.Command(compiler, prefix+"V3", prefix+"WX", prefix+"DVERSION="+protocol.AppVersion,
		prefix+"DPAYLOAD="+escape(stage), prefix+"DOUTPUT="+escape(output), script)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("compile Windows installer: %w\n%s", err, out)
	}
	if err = verifyWindowsInstaller(extractor, output, stage); err != nil {
		return err
	}
	releases := filepath.Join(binDir, "releases")
	if err = os.MkdirAll(releases, 0755); err != nil {
		return err
	}
	return os.Rename(output, filepath.Join(releases, name))
}

func windowsExtractor() (string, error) {
	for _, name := range []string{"7zz", "7z"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("Windows installer verification requires 7-Zip (7zz or 7z)")
}

func verifyWindowsInstaller(extractor, installer, payload string) error {
	dir := filepath.Join(payload, "extracted")
	if out, err := exec.Command(extractor, "x", "-y", "-o"+dir, installer).CombinedOutput(); err != nil {
		return fmt.Errorf("extract Windows installer for verification: %w\n%s", err, out)
	}
	files := map[string][]string{}
	if err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			files[entry.Name()] = append(files[entry.Name()], path)
		}
		return err
	}); err != nil {
		return err
	}
	for _, name := range []string{"wingsh-desktop.exe", "wingsh.exe", "wingsh-privacy-worker.exe", "wingsh.ico", "THIRD_PARTY_NOTICES.txt", "uninstall.exe"} {
		if len(files[name]) != 1 {
			return fmt.Errorf("Windows installer must contain one %s", name)
		}
		actual, err := os.ReadFile(files[name][0])
		if err != nil {
			return err
		}
		if len(actual) == 0 {
			return fmt.Errorf("Windows installer contains an empty %s", name)
		}
		if name == "uninstall.exe" {
			continue
		}
		expected, err := os.ReadFile(filepath.Join(payload, name))
		if err != nil {
			return err
		}
		if !bytes.Equal(actual, expected) {
			return fmt.Errorf("Windows installer payload differs from the verified build: %s", name)
		}
	}
	return nil
}
