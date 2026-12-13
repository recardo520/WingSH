package workspacepath

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeAndDirectoryBoundaries(t *testing.T) {
	base := t.TempDir()
	a := filepath.Join(base, "a")
	ab := filepath.Join(base, "ab")
	child := filepath.Join(a, "child")
	for _, p := range []string{a, ab, child} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	real, err := Normalize(a)
	if err != nil {
		t.Fatal(err)
	}
	c, err := Normalize(child)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Normalize(ab)
	if err != nil {
		t.Fatal(err)
	}
	if !Contains(real, real) || !Contains(real, c) || Contains(real, b) || Contains(c, real) {
		t.Fatal("invalid directory boundary")
	}
	root := filepath.VolumeName(real) + string(filepath.Separator)
	if !Contains(root, c) {
		t.Fatal("root did not contain child")
	}
	link := filepath.Join(base, "alias")
	if err = os.Symlink(a, link); err == nil {
		alias, err := Normalize(link)
		if err != nil || alias != real {
			t.Fatalf("alias=%q real=%q err=%v", alias, real, err)
		}
	}
	file := filepath.Join(base, "file")
	if err = os.WriteFile(file, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, filepath.Join(base, "missing")} {
		if _, err = Normalize(path); err == nil {
			t.Fatalf("invalid directory accepted: %s", path)
		}
	}
}
