package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestMacSkillBundleIdentityAndExecutable(t *testing.T) {
	for _, test := range []struct {
		name, bundle string
		executable   bool
		want         string
	}{
		{"Doubao", "com.bot.pc.doubao", true, "doubao"},
		{"Renamed AI", "com.bot.pc.doubao", true, "doubao"},
		{"Doubao", "com.example.browser", true, ""},
		{"Doubao", "com.bot.pc.doubao", false, ""},
		{"ChatGPT", "com.openai.codex", true, "codex"},
		{"ChatGPT", "com.openai.chat", true, ""},
	} {
		t.Run(test.name+test.bundle+fmt.Sprint(test.executable), func(t *testing.T) {
			app := filepath.Join(t.TempDir(), test.name+".app")
			plist := fmt.Sprintf(`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>%s</string><key>CFBundleName</key><string>%s</string><key>CFBundleExecutable</key><string>main</string></dict></plist>`, test.bundle, test.name)
			writeSkillFixture(t, filepath.Join(app, "Contents", "Info.plist"), plist, 0644)
			if test.executable {
				writeSkillFixture(t, filepath.Join(app, "Contents", "MacOS", "main"), "must not execute", 0755)
			}
			apps, err := macSkillApps(context.Background(), []string{app})
			if err != nil {
				t.Fatal(err)
			}
			if test.want == "" && len(apps) != 0 || test.want != "" && apps[test.want].path == "" {
				t.Fatal("incorrect bundle detection", apps)
			}
		})
	}
}

func TestMacSkillDiscoveryOnThisMachine(t *testing.T) {
	expected := os.Getenv("WINGSH_TEST_LOCAL_AI_TOOL")
	if expected == "" {
		t.Skip("set WINGSH_TEST_LOCAL_AI_TOOL for a local installation check")
	}
	apps, err := discoverSkillTools()
	if err != nil {
		t.Logf("Incomplete discovery: %v", err)
	}
	for id, evidence := range apps {
		if evidence.path != "" {
			t.Logf("%s: %s (%s)", id, evidence.path, evidence.source)
		}
	}
	if apps[expected].path == "" {
		t.Fatalf("local %s was not detected", expected)
	}
}
