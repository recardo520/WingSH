package core

import (
	"bufio"
	"crypto/cipher"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

// Real SSH, Python helper and system SFTP process, with synthetic sudo
// authentication. This fixture does not test the system's PAM/sudoers policy.
func TestPrivilegedFileTransportLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix SFTP helper")
	}
	found := false
	for _, name := range []string{"/usr/lib/openssh/sftp-server", "/usr/lib/ssh/sftp-server", "/usr/libexec/sftp-server"} {
		if _, err := os.Stat(name); err == nil {
			found = true
		}
	}
	if !found {
		t.Skip("system SFTP server missing")
	}
	const password = "synthetic-sudo-password"
	handler := func(command string, ch ssh.Channel) uint32 {
		if !strings.HasPrefix(command, "/usr/bin/sudo -k -S -p '") {
			return localAgentlessExec(command, ch)
		}
		fields := strings.Fields(command)
		marker := strings.Trim(fields[4], "'")
		io.WriteString(ch.Stderr(), marker)
		reader := bufio.NewReader(ch)
		line, err := reader.ReadString('\n')
		if err != nil || line != password+"\n" {
			return 12
		}
		_, helper, ok := strings.Cut(command, " -- ")
		if !ok {
			return 13
		}
		return localAgentlessExecInput(helper, ch, reader)
	}
	h := startSFTPLoopbackWithExec(t, "confirm", 3, handler)
	c := h.core
	key := make([]byte, 32)
	rand.Read(key)
	c.secrets.key = func(string, bool) (cipher.AEAD, error) { return credential.Cipher(key) }
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "file-auth", HostIDs: []string{h.host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("f", 64)
	grantAccess(t, c, token, w.ID, t.TempDir())
	request := accessRPC(c, token, "secrets.request", protocol.SecretParams{Environment: "test", IdempotencyKey: "local-password", Items: []protocol.SecretItem{{Key: "OPS", Type: "password", Purpose: "test file authentication"}}})
	if !request.OK {
		t.Fatal(request.Error)
	}
	if err = c.DecideProjectSecrets(SecretDecision{ID: request.Data.(protocol.SecretStatus).RequestID, Action: "save", Values: map[string]string{"OPS": password}}, nil); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(path, "config")
	if err = os.WriteFile(path, []byte("original\n"), 0640); err != nil {
		t.Fatal(err)
	}
	params := protocol.FileParams{ConnectionID: h.connID, Path: path, Action: "put", Text: "changed\n", ExpectedSHA256: fileHash([]byte("original\n")), SudoSecret: "OPS", SudoEnvironment: "test", RunAs: "root", IdempotencyKey: "put-privileged"}
	run := func(p protocol.FileParams) protocol.Job {
		t.Helper()
		response := accessRPC(c, token, "file.privileged", p)
		if !response.OK {
			t.Fatal(response.Error)
		}
		job := response.Data.(protocol.Job)
		if job.State != "pending_approval" {
			t.Fatal("file auth bypassed review", job.State)
		}
		if _, err := c.Approve(job.ID, job.ExecutionDigest, true); err != nil {
			t.Fatal(err)
		}
		done := waitJob(t, c, job.ID)
		if done.State != "succeeded" {
			t.Fatal("privileged file job failed", done.State, done.Error)
		}
		return done
	}
	job := run(params)
	if job.FileEvidence == nil || job.FileEvidence.State != "applied" || job.FileApply == nil {
		t.Fatal("missing file evidence", job)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "changed\n" {
		t.Fatal("file not changed", err)
	}
	again := accessRPC(c, token, "file.privileged", params)
	if !again.OK || again.Data.(protocol.Job).ID != job.ID {
		t.Fatal("duplicate privileged submission", again.Error)
	}
	rollback := params
	rollback.Action, rollback.ID, rollback.Text, rollback.Path, rollback.ExpectedSHA256, rollback.IdempotencyKey = "rollback", job.FileApply.ChangeID, "", "", "", "rollback-privileged"
	restored := run(rollback)
	if restored.FileEvidence == nil || restored.FileEvidence.State != "applied" {
		t.Fatal("rollback evidence missing")
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != "original\n" {
		t.Fatal("rollback did not restore original")
	}
	get := params
	get.Action, get.Text, get.ExpectedSHA256, get.IdempotencyKey = "get", "", "", "get-privileged"
	read := run(get)
	output, err := c.Output(protocol.ListParams{ID: read.ID}, false)
	if err != nil {
		t.Fatal(err)
	}
	text := ""
	for _, event := range output.Events {
		text += event.Text
	}
	if !strings.Contains(text, "original") || strings.Contains(text, password) {
		t.Fatal("missing read or leaked authentication")
	}
}
