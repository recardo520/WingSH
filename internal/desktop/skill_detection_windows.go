package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func skillSearchPath(home string) ([]string, error) {
	machine, mErr := registryPath(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`)
	user, uErr := registryPath(registry.CURRENT_USER, `Environment`)
	dirs := filepath.SplitList(machine + ";" + user + ";" + os.Getenv("PATH"))
	dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	if root := os.Getenv("APPDATA"); filepath.IsAbs(root) {
		dirs = append(dirs, filepath.Join(root, "npm"))
	}
	if root := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(root) {
		dirs = append(dirs, filepath.Join(root, "Microsoft", "WinGet", "Links"))
	}
	return dirs, errors.Join(mErr, uErr)
}

func platformSkillApps(home string, _ []string) (map[string]skillEvidence, error) {
	apps := map[string]skillEvidence{}
	var errs []error
	for _, hive := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			found, err := registeredSkillApps(hive, view)
			if err != nil {
				errs = append(errs, err)
			}
			for id, evidence := range found {
				apps[id] = evidence
			}
			for id, spec := range skillApps {
				for _, exe := range spec.executables {
					key, err := registry.OpenKey(hive, `Software\Microsoft\Windows\CurrentVersion\App Paths\`+exe, registry.QUERY_VALUE|view)
					if errors.Is(err, registry.ErrNotExist) {
						continue
					}
					if err != nil {
						errs = append(errs, err)
						continue
					}
					path, _, err := key.GetStringValue("")
					key.Close()
					if err == nil {
						path, err = expandWindowsValue(path)
					}
					path = strings.Trim(path, `"`)
					if err != nil {
						errs = append(errs, err)
					} else if strings.EqualFold(filepath.Base(path), exe) && skillExecutable(path, "windows") {
						apps[id] = skillEvidence{"application", path}
					}
				}
			}
		}
	}
	const packagesPath = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`
	packages, err := registry.OpenKey(registry.CURRENT_USER, packagesPath, registry.ENUMERATE_SUB_KEYS)
	if err == nil {
		names, err := packages.ReadSubKeyNames(-1)
		if err != nil {
			errs = append(errs, err)
		}
		for _, name := range names {
			if !strings.HasPrefix(name, "OpenAI.Codex_") {
				continue
			}
			key, err := registry.OpenKey(packages, name, registry.QUERY_VALUE)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			root, err := skillRegistryString(key, "PackageRootFolder")
			key.Close()
			if err != nil {
				errs = append(errs, err)
			} else if filepath.IsAbs(root) {
				id, evidence, err := windowsStoreSkillApp(root)
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
				} else if id != "" {
					apps[id] = evidence
				}
			}
		}
		packages.Close()
	} else if !errors.Is(err, registry.ErrNotExist) {
		errs = append(errs, err)
	}
	// Common per-user and machine install roots also cover unregistered copies.
	for _, base := range []string{os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
		if !filepath.IsAbs(base) {
			continue
		}
		for _, prefix := range []string{"", "Programs"} {
			for id, spec := range skillApps {
				for _, name := range spec.names {
					if found, evidence := windowsSkillApp(name, filepath.Join(base, prefix, name), ""); found != "" && apps[id].path == "" {
						apps[id] = evidence
					}
				}
			}
		}
	}
	return apps, errors.Join(errs...)
}

func skillRegistryString(key registry.Key, name string) (string, error) {
	value, _, err := key.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return expandWindowsValue(value)
}

func registeredSkillApps(hive registry.Key, view uint32) (map[string]skillEvidence, error) {
	apps := map[string]skillEvidence{}
	root, err := registry.OpenKey(hive, `Software\Microsoft\Windows\CurrentVersion\Uninstall`, registry.ENUMERATE_SUB_KEYS|view)
	if errors.Is(err, registry.ErrNotExist) {
		return apps, nil
	}
	if err != nil {
		return apps, err
	}
	defer root.Close()
	names, err := root.ReadSubKeyNames(-1)
	var errs []error
	if err != nil {
		errs = append(errs, err)
	}
	for _, name := range names {
		key, err := registry.OpenKey(root, name, registry.QUERY_VALUE|view)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		displayName, nErr := skillRegistryString(key, "DisplayName")
		if nErr != nil {
			errs = append(errs, nErr)
		} else if skillAppID(displayName) != "" {
			location, lErr := skillRegistryString(key, "InstallLocation")
			icon, iErr := skillRegistryString(key, "DisplayIcon")
			if err := errors.Join(lErr, iErr); err != nil {
				errs = append(errs, err)
			} else if id, evidence := windowsSkillApp(displayName, location, icon); id != "" {
				apps[id] = evidence
			}
		}
		key.Close()
	}
	return apps, errors.Join(errs...)
}

func expandWindowsValue(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	value, err := registry.ExpandString(value)
	if err != nil {
		return "", fmt.Errorf("应用安装路径: %w", err)
	}
	return value, nil
}
