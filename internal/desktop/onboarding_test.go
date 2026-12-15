package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"testing"
	"wingsh/internal/core"
	"wingsh/internal/credential"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func TestOnboardingRemembersEachVersion(t *testing.T) {
	dir := t.TempDir()
	first, err := onboardingStatus(dir, "1.0.2", "release-build")
	if err != nil || !first.FirstUse || first.Seen || !first.Automatic {
		t.Fatalf("first status: %+v %v", first, err)
	}
	if err := markOnboardingSeen(dir, "1.0.2"); err != nil {
		t.Fatal(err)
	}
	if err := markOnboardingSeen(dir, "1.0.2"); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"1.0.3", "1.0.4"} {
		status, err := onboardingStatus(dir, version, "release-build")
		if err != nil || status.Seen || status.FirstUse {
			t.Fatalf("upgrade: %+v %v", status, err)
		}
		if err := markOnboardingSeen(dir, version); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range []string{"1.0.2", "1.0.3", "1.0.4"} {
		status, err := onboardingStatus(dir, version, "different-build-same-version")
		if err != nil || !status.Seen || status.FirstUse {
			t.Fatalf("reinstall/downgrade: %+v %v", status, err)
		}
	}
	record, err := readOnboardingRecord(dir)
	if err != nil || len(record.SeenVersions) != 3 {
		t.Fatalf("duplicate version record: %+v %v", record, err)
	}
	for _, build := range []string{"", "development"} {
		status, err := onboardingStatus(dir, "1.0.5", build)
		if err != nil || status.Automatic {
			t.Fatalf("development must not auto-present: %+v %v", status, err)
		}
	}
	info, err := os.Stat(filepath.Join(dir, "onboarding.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %v", info.Mode())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected temporary files: %v %v", entries, err)
	}
}

func TestOnboardingDoesNotDiscardInvalidPreferences(t *testing.T) {
	for _, contents := range []string{`null`, `{}`, `{"schema":1}`, `{"schema":1,"seen_versions":null}`, `{`, `{"schema":2,"seen_versions":[]}`, `{"schema":1,"seen_versions":[]} {}`, `{"schema":1,"seen_versions":[""]}`, `{"schema":1,"unknown":true}`, string(bytes.Repeat([]byte("x"), (1<<20)+1))} {
		dir := t.TempDir()
		path := filepath.Join(dir, "onboarding.json")
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := onboardingStatus(dir, "1.0.2", "release"); err == nil {
			t.Fatal("accepted invalid preferences")
		}
		if err := markOnboardingSeen(dir, "1.0.2"); err == nil {
			t.Fatal("replaced invalid preferences")
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != contents {
			t.Fatal("modified existing preferences", err)
		}
	}
}

func TestOnboardingRejectsForeignVersion(t *testing.T) {
	service := New(nil)
	if err := service.MarkOnboardingSeen("future"); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatal("accepted mismatched version")
	}
	if _, err := service.GetOnboardingStatus(); err == nil {
		t.Fatal("accepted unavailable preferences")
	}
}

func TestOnboardingServiceSerializesPresentationRecords(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c, err := core.New(db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	service := New(c)
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			if err := service.MarkOnboardingSeen(protocol.AppVersion); err != nil {
				t.Error(err)
			}
			status, err := service.GetOnboardingStatus()
			if err != nil || !status.Seen || status.FirstUse || status.Version != protocol.AppVersion {
				t.Errorf("invalid persisted status: %+v %v", status, err)
			}
		})
	}
	group.Wait()
	record, err := readOnboardingRecord(dir)
	if err != nil || len(record.SeenVersions) != 1 {
		t.Fatalf("duplicate/lost records: %+v %v", record, err)
	}
}

func TestOnboardingRejectsSpecialFilesAndPreservesWriteFailures(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "onboarding.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := onboardingStatus(dir, "1.0.2", "release"); err == nil {
		t.Fatal("accepted directory")
	}
	if err := markOnboardingSeen(dir, "1.0.2"); err == nil {
		t.Fatal("replaced a directory")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "other.json")
	original := []byte(`{"schema":1,"seen_versions":["1.0.0"]}`)
	if err := os.WriteFile(target, original, 0600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if err := markOnboardingSeen(dir, "1.0.2"); err == nil {
			t.Fatal("replaced a symlink")
		}
		got, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(got, original) {
			t.Fatal("changed symlink target", err)
		}
	}
	if err := markOnboardingSeen(filepath.Join(dir, "missing"), "1.0.2"); err == nil {
		t.Fatal("silenced write failure")
	}
}
