package kube

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestExecImportReviewAndChangedProgram(t *testing.T) {
	dir := t.TempDir()
	program, marker, config := filepath.Join(dir, "credential-plugin"), filepath.Join(dir, "called"), filepath.Join(dir, "config")
	mode := os.FileMode(0700)
	if runtime.GOOS == "windows" {
		program += ".exe"
		mode = 0600 // Windows executable files do not have Unix execute bits.
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, image, mode); err != nil {
		t.Fatal(err)
	}
	yaml := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: one
  cluster: {server: https://example.invalid}
contexts:
- name: local
  context: {cluster: one, user: viewer}
users:
- name: viewer
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      interactiveMode: Never
      command: %q
      args: ['-test.run=^TestKubeExecCredentialFixture$']
      env:
      - name: WINGSH_TEST_KUBE_EXEC_MARKER
        value: %q
`, program, marker)
	if err := os.WriteFile(config, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	src := protocol.KubeSource{Path: config}
	initial, selected, err := Read(src)
	if err != nil || len(selected) != 0 || initial.Contexts[0].Blocked != "auth_review" || initial.Contexts[0].Exec == nil {
		t.Fatal(initial, err)
	}
	src.Context, src.ConfigDigest = "local", initial.Digest
	reviewed, selected, err := Read(src)
	if err != nil || len(selected) != 0 || reviewed.Contexts[0].Exec == nil {
		t.Fatal(reviewed, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("preview executed plugin")
	}
	src.TrustExec, src.ExecReview = true, reviewed.Contexts[0].Exec.Digest
	final, selected, err := Read(src)
	if err != nil || final.Digest != reviewed.Digest || selected["local"].Exec == nil || final.Contexts[0].Blocked != "" {
		t.Fatal("approval changed review digest", final, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("import executed plugin")
	}
	snapshot, err := ResolveAuth(context.Background(), selected["local"])
	if err != nil || snapshot.Token != "synthetic-token" {
		t.Fatal("trusted auth failed", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("plugin did not run")
	}
	if err := os.WriteFile(program, append(image, 0), mode); err != nil {
		t.Fatal(err)
	}
	os.Remove(marker)
	if _, err := ResolveAuth(context.Background(), selected["local"]); err == nil {
		t.Fatal("changed program retained trust")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("changed program ran")
	}
}

func TestKubeExecCredentialFixture(t *testing.T) {
	marker := os.Getenv("WINGSH_TEST_KUBE_EXEC_MARKER")
	if marker == "" {
		return
	}
	if err := os.WriteFile(marker, []byte("called"), 0600); err != nil {
		os.Exit(1)
	}
	fmt.Print(`{"apiVersion":"client.authentication.k8s.io/v1","kind":"ExecCredential","status":{"token":"synthetic-token"}}`)
	os.Exit(0)
}

func TestTokenFileRequiresExplicitPickerAndFreezesBytes(t *testing.T) {
	dir := t.TempDir()
	token := filepath.Join(dir, "token")
	if err := os.WriteFile(token, []byte("synthetic-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	yaml := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: one
  cluster: {server: https://example.invalid}
contexts:
- name: local
  context: {cluster: one, user: viewer}
users:
- name: viewer
  user: {tokenFile: %q}
`, token)
	src := protocol.KubeSource{Path: filepath.Join(dir, "config")}
	os.WriteFile(src.Path, []byte(yaml), 0600)
	preview, selected, err := Read(src)
	if err != nil || len(selected) != 0 || preview.Contexts[0].Blocked != "external_files" || preview.Contexts[0].Files[0] != "token" {
		t.Fatal(preview, err)
	}
	src.Context, src.ConfigDigest = "local", preview.Digest
	if _, _, err := Read(src); err == nil {
		t.Fatal("implicitly opened tokenFile")
	}
	src.Token = token
	picked, selected, err := Read(src)
	if err != nil || selected["local"].Token != "synthetic-token" {
		t.Fatal(err)
	}
	os.WriteFile(token, []byte("different-token\n"), 0600)
	next, _, err := Read(src)
	if err != nil || next.Digest == picked.Digest || !strings.Contains(selected["local"].Token, "synthetic") {
		t.Fatal("token contents not frozen", err)
	}
}
