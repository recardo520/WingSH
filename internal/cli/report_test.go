package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReportLocalSaveDoesNotOverwrite(t *testing.T) {
	file := filepath.Join(t.TempDir(), "report.md")
	if err := saveReport(file, "redacted report"); err != nil {
		t.Fatal(err)
	}
	if err := saveReport(file, "replacement"); err == nil {
		t.Fatal("overwrote existing file")
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != "redacted report" {
		t.Fatal(string(b), err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
}
