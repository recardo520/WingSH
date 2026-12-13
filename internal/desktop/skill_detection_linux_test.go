package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxSkillDiscoveryUsesXDGApplications(t *testing.T) {
	home, data, system := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_DATA_DIRS", system)
	executable := filepath.Join(t.TempDir(), "zed")
	writeSkillFixture(t, executable, "must not execute", 0755)
	entry := filepath.Join(data, "applications", "dev.zed.Zed.desktop")
	writeSkillFixture(t, entry, "[Desktop Entry]\nType=Application\nName=Zed\nExec="+executable+" %U\n", 0644)
	apps, err := platformSkillApps(home, nil)
	if err != nil || apps["zed"].path != entry {
		t.Fatal("XDG application not detected", apps, err)
	}
	if err := os.Remove(executable); err != nil {
		t.Fatal(err)
	}
	apps, err = platformSkillApps(home, nil)
	if err != nil || apps["zed"].path != "" {
		t.Fatal("stale XDG application detected", apps, err)
	}
}
