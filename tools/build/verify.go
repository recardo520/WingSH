package main

import (
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/pe"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"unicode/utf16"

	"github.com/tc-hib/winres"
	"wingsh/internal/protocol"
)

func verifyReleaseComponents(dir string, target buildTarget, buildID string, source updateSource) error {
	names := componentNames(target.OS)
	worker, err := os.ReadFile(filepath.Join(dir, names[1]))
	if err != nil {
		return err
	}
	workerSHA := fmt.Sprintf("%x", sha256.Sum256(worker))
	for i, name := range names {
		path := filepath.Join(dir, name)
		info, err := buildinfo.ReadFile(path)
		if err != nil {
			return err
		}
		settings := map[string]string{}
		for _, setting := range info.Settings {
			settings[setting.Key] = setting.Value
		}
		if settings["GOOS"] != target.OS || settings["GOARCH"] != target.Arch {
			return fmt.Errorf("%s: executable platform differs from %s/%s", name, target.OS, target.Arch)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if i != 1 && !bytes.Contains(data, []byte(buildID)) {
			return fmt.Errorf("%s: build ID mismatch", name)
		}
		if i == 2 && source.repo != "" && (!bytes.Contains(data, []byte(source.repo)) || !bytes.Contains(data, []byte(source.key))) {
			return fmt.Errorf("%s: missing update source or public key", name)
		}
		if i == 2 && !bytes.Contains(data, []byte(workerSHA)) {
			return fmt.Errorf("%s: model worker SHA256 mismatch", name)
		}
		if target.OS == "windows" {
			if err := verifyWindowsExecutable(data, i == 2); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	if target.OS == runtime.GOOS && target.Arch == runtime.GOARCH {
		data, err := exec.Command(filepath.Join(dir, names[0]), "version", "--json").Output()
		if err != nil {
			return fmt.Errorf("release CLI cannot report its version: %w", err)
		}
		var version struct {
			AppVersion string `json:"app_version"`
			BuildID    string `json:"build_id"`
		}
		if err = json.Unmarshal(data, &version); err != nil {
			return err
		}
		if version.AppVersion != protocol.AppVersion || version.BuildID != buildID {
			return fmt.Errorf("release CLI version or build ID mismatch")
		}
	}
	return nil
}

func verifyWindowsExecutable(data []byte, desktop bool) error {
	exe, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer exe.Close()
	header, ok := exe.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || exe.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return fmt.Errorf("Windows payload must be x64")
	}
	subsystem := uint16(pe.IMAGE_SUBSYSTEM_WINDOWS_CUI)
	if desktop {
		subsystem = pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
	}
	if header.Subsystem != subsystem {
		return fmt.Errorf("unexpected Windows executable subsystem: %d", header.Subsystem)
	}
	resources, err := winres.LoadFromEXE(bytes.NewReader(data))
	if err != nil {
		return err
	}
	icons := 0
	resources.Walk(func(kind, _ winres.Identifier, _ uint16, _ []byte) bool {
		if kind == winres.RT_ICON {
			icons++
		}
		return true
	})
	if icons != 5 || len(resources.Get(winres.RT_MANIFEST, winres.ID(1), winres.LCIDDefault)) == 0 {
		return fmt.Errorf("Windows executable icon or manifest is missing")
	}
	if _, err = resources.GetIcon(winres.ID(1)); err != nil {
		return err
	}
	var version bytes.Buffer
	if err = binary.Write(&version, binary.LittleEndian, utf16.Encode([]rune(protocol.AppVersion))); err != nil {
		return err
	}
	if !bytes.Contains(resources.Get(winres.RT_VERSION, winres.ID(1), winres.LCIDDefault), version.Bytes()) {
		return fmt.Errorf("Windows product version mismatch")
	}
	return nil
}
