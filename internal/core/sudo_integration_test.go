package core

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wingsh/internal/credential"
	"wingsh/internal/ipc"
	"wingsh/internal/protocol"
)

// Exercise the compiled CLI, real dispatcher, SSH and password-authenticated
// sudo together. All identities, credentials and files belong to this fixture.
func TestDockerSudoIntegration(t *testing.T) {
	if os.Getenv("WINGSH_SUDO_INTEGRATION") != "1" {
		t.Skip("set WINGSH_SUDO_INTEGRATION=1")
	}
	c := securityCore(t)
	host, conn, _, password := dockerSSHHost(t, c, "linux/"+runtime.GOARCH)
	t.Cleanup(func() { c.Close() })
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	c.secrets.key = func(string, bool) (cipher.AEAD, error) { return credential.Cipher(key) }
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.SaveWorkspace(WorkspaceInput{Name: "sudo-integration", LocalPath: cwd, HostIDs: []string{host.ID}}); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "ws-sudo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	server, err := ipc.Start(dir, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	cli := filepath.Join(t.TempDir(), "wingsh")
	build := exec.Command("go", "build", "-o", cli, "./cmd/wingsh")
	build.Dir = "../.."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v %s", err, output)
	}
	script := filepath.Join(t.TempDir(), "identity.sh")
	if err = os.WriteFile(script, []byte("printf 'uid='; /usr/bin/id -u\nif read unexpected; then exit 9; fi\nexit 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	provisioned := map[string]bool{}
	for _, tc := range []struct {
		name, want string
		args       []string
		wrong      bool
	}{
		{"argv", "0\n", []string{"--", "/usr/bin/id", "-u"}, false},
		{"script-eof", "uid=0\n", []string{"--file", script}, false},
		{"wrong-password", "", []string{"--", "/usr/bin/id", "-u"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			secret, value := "OPS", password
			if tc.wrong {
				secret, value = "OPS_WRONG", password+"-invalid"
			}
			missing := !provisioned[secret]
			args := []string{"--data-dir", dir, "--caller", "codex", "--session", "sudo-integration", "run", host.ID,
				"--connection", conn.ID, "--sudo-secret", secret, "--environment", "test", "--provision-purpose", "Isolated sudo test",
				"--idempotency-key", "sudo-" + tc.name, "--run-timeout", "10s", "--async", "--json"}
			cmd := exec.CommandContext(ctx, cli, append(args, tc.args...)...)
			var output, diagnostic bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &diagnostic
			if err := cmd.Run(); err != nil {
				t.Fatalf("sudo CLI: %v stdout=%s stderr=%s", err, &output, &diagnostic)
			}
			var job protocol.Job
			if err := json.Unmarshal(output.Bytes(), &job); err != nil || job.ID == "" || (job.State == "pending_approval") != missing || missing && job.Started {
				t.Fatalf("approval must match missing credential state (%t): %v %s", missing, err, &output)
			}
			detail, err := c.Details(job.ID)
			if err != nil || detail.Execution.ExecProtocol != "sudo_v2" || detail.Execution.Sudo == nil || detail.SecretReview == nil {
				t.Fatalf("expected structured sudo and secret review: %v", err)
			}
			if (len(detail.SecretReview.Missing) > 0) != missing {
				t.Fatal("credential entry requirements changed unexpectedly")
			}
			if missing {
				decision := SecretDecision{ID: job.ID, Action: "job_once", Digest: job.ExecutionDigest, Values: map[string]string{secret: value}}
				if err := c.DecideProjectSecrets(decision, nil); err != nil {
					t.Fatal(err)
				}
				provisioned[secret] = true
			}
			done := waitJob(t, c, job.ID)
			page, err := c.Output(protocol.ListParams{ID: job.ID}, false)
			if err != nil {
				t.Fatal(err)
			}
			var text strings.Builder
			for _, event := range page.Events {
				if event.Stream == "stdout" {
					text.WriteString(event.Text)
				}
			}
			wantState, wantCode := "succeeded", 0
			if tc.wrong {
				wantState, wantCode = "failed", 1
			}
			if done.State != wantState || done.RemoteExitCode == nil || *done.RemoteExitCode != wantCode || text.String() != tc.want {
				t.Fatalf("sudo execution state=%s exit=%v error=%v output=%q", done.State, done.RemoteExitCode, done.Error, text.String())
			}
			rawPage, err := json.Marshal(page)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(output.Bytes(), []byte(value)) || bytes.Contains(diagnostic.Bytes(), []byte(value)) || bytes.Contains(rawPage, []byte(value)) {
				t.Fatal("authentication value leaked into CLI or job output")
			}
		})
	}
}
