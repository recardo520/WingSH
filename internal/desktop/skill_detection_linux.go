package desktop

import (
	"os"
	"path/filepath"
)

func platformSkillApps(home string, dirs []string) (map[string]skillEvidence, error) {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataHome) {
		dataHome = filepath.Join(home, ".local", "share")
	}
	dataDirs := os.Getenv("XDG_DATA_DIRS")
	if dataDirs == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	roots := []string{filepath.Join(dataHome, "applications")}
	for _, dir := range filepath.SplitList(dataDirs) {
		if filepath.IsAbs(dir) {
			roots = append(roots, filepath.Join(dir, "applications"))
		}
	}
	flatpakRoots := []string{filepath.Join(home, ".local", "share", "flatpak"), "/var/lib/flatpak"}
	for _, root := range flatpakRoots {
		roots = append(roots, filepath.Join(root, "exports", "share", "applications"))
	}
	roots = append(roots, "/var/lib/snapd/desktop/applications")
	return scanDesktopSkillApps(roots, dirs, flatpakRoots)
}
