package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestExchangeMacUpdate(t *testing.T) {
	for _, tc := range []string{"success", "launch rejected", "installation changed", "missing stage", "rollback blocked"} {
		t.Run(tc, func(t *testing.T) {
			root := t.TempDir()
			app := filepath.Join(root, "WingSH.app")
			stage := filepath.Join(root, "staging")
			next := filepath.Join(stage, "WingSH.app")
			mkdir := func(path string) os.FileInfo {
				t.Helper()
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				return info
			}
			same := func(path string, expected os.FileInfo) {
				t.Helper()
				info, err := os.Stat(path)
				if err != nil || !os.SameFile(info, expected) {
					t.Fatalf("wrong bundle at %s: %v", path, err)
				}
			}
			original := mkdir(app)
			want := original
			newApp := mkdir(next)
			switch tc {
			case "success":
				want = newApp
			case "installation changed":
				if err := os.Rename(app, app+".moved"); err != nil {
					t.Fatal(err)
				}
				want = mkdir(app)
			case "missing stage":
				if err := os.Remove(next); err != nil {
					t.Fatal(err)
				}
			}
			called := false
			err := exchangeMacUpdate(app, next, original, func() error {
				called = true
				same(app, newApp)
				same(next, original)
				if tc == "success" {
					return nil
				}
				if tc == "rollback blocked" {
					if err := os.Rename(app, app+".moved"); err != nil {
						t.Fatal(err)
					}
				}
				return errors.New("launch rejected")
			})
			if (err == nil) != (tc == "success") || called != (tc != "installation changed" && tc != "missing stage") {
				t.Fatalf("unexpected launch=%v, err=%v", called, err)
			}
			if tc == "rollback blocked" {
				same(next, original)
				return
			}
			same(app, want)
			if _, err := os.Stat(stage); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staging directory still exists: %v", err)
			}
		})
	}
}

func TestMacBundleIdentity(t *testing.T) {
	app := t.TempDir()
	contents := filepath.Join(app, "Contents")
	if err := os.Mkdir(contents, 0700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"io.wingsh.desktop", "other.app"} {
		plist := fmt.Sprintf(`<?xml version="1.0"?><plist version="1.0"><dict>
			<key>CFBundleIdentifier</key><string>%s</string>
			<key>CFBundleExecutable</key><string>wingsh-desktop</string>
			<key>CFBundleShortVersionString</key><string>1.2.3</string>
			<key>CFBundleVersion</key><string>1.2.3</string>
			</dict></plist>`, id)
		if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0600); err != nil {
			t.Fatal(err)
		}
		if err := checkMacBundle(t.Context(), app, "1.2.3"); (err == nil) != (id == "io.wingsh.desktop") {
			t.Fatal(id, err)
		}
		if checkMacBundle(t.Context(), app, "1.2.4") == nil || verifyMacUpdate(t.Context(), app, "1.2.3") == nil {
			t.Fatal("accepted wrong version or missing binary")
		}
	}
}
