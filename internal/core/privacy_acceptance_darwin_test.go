//go:build darwin

package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

// Real controlling PTYs exercise no-echo input. Prompt text emulates sudo,
// SSH and mysql; no OS privileges or external authentication are requested.
func TestPrivacyAcceptanceNoEchoPasswordPTY(t *testing.T) {
	for _, prompt := range []string{"[sudo] password for fixture:", "fixture@localhost's password:", "Enter password:"} {
		t.Run(prompt, func(t *testing.T) {
			c := securityCore(t)
			term, h := attachTestTerminal(t, c, "auto", false)
			cfg := store.DefaultPrivacy()
			cfg.Mode = "rules"
			if _, err := c.SaveAppPrivacy(cfg); err != nil {
				t.Fatal(err)
			}
			token := strings.Repeat("p", 64)
			attached, err := c.TerminalAttach(t.Context(), protocol.TerminalAttachParams{ID: term.view.ID, Mode: "control", Caller: "privacy-test", SessionID: "noecho", SessionToken: token})
			if err != nil || attached.Terminal == nil {
				t.Fatal(err)
			}
			params := protocol.TerminalParams{ID: term.view.ID, Caller: "privacy-test", SessionToken: token, InputLease: attached.Terminal.InputLease, WriteEpoch: attached.Terminal.WriteEpoch}
			secret := "FixtureNoEchoSecret156"
			alias := c.snapshotPrivacy(h.ID).engine.Text("PASSWORD=" + secret)
			aliases := lifecycleAlias.FindAllString(alias, -1)
			if len(aliases) != 1 {
				t.Fatal("missing prompt alias")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			script := `stty -echo; printf '%s' "$FIXTURE_PROMPT"; IFS= read -r answer; printf '\r\nAUTH_FAIL code:401\r\n'; printf 'DEBUG password=%s\r\n' "$answer"; stty echo; printf 'prompt complete\r\n'`
			cmd := exec.CommandContext(ctx, "/usr/bin/script", "-q", "/dev/null", "/bin/sh", "-c", script)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "TERM=xterm-256color", "FIXTURE_PROMPT=" + prompt}
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			cmd.Stdout, cmd.Stderr = writer, writer
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cancel(); input.Close(); _ = cmd.Process.Kill() }()
			term.stdin = input
			var mu sync.Mutex
			var raw bytes.Buffer
			updates := make(chan struct{}, 1)
			copied := make(chan error, 1)
			go func() {
				var failure error
				b := make([]byte, 4096)
				for {
					n, err := reader.Read(b)
					if n > 0 {
						mu.Lock()
						raw.Write(b[:n])
						mu.Unlock()
						if e := term.model.Append(b[:n]); e != nil {
							failure = e
							break
						}
						select {
						case updates <- struct{}{}:
						default:
						}
					}
					if err != nil {
						if err != io.EOF {
							failure = err
						}
						break
					}
				}
				copied <- failure
			}()
			for {
				mu.Lock()
				ready := strings.Contains(raw.String(), prompt)
				mu.Unlock()
				if ready {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("no-echo prompt not rendered")
				case <-updates:
				}
			}
			screen, err := c.TerminalRead(t.Context(), params, false)
			if err != nil || screen.Screen == nil || !strings.Contains(strings.Join(screen.Screen.Lines, "\n"), prompt) {
				t.Fatal("AI could not understand authentication prompt", err)
			}
			params.Data = []byte(aliases[0] + "\n")
			if _, err := c.TerminalInput(params, false); err != nil {
				t.Fatal("AI could not submit opaque credential", err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatal("no-echo program failed", err)
			}
			writer.Close()
			if err := <-copied; err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			plain := raw.String()
			mu.Unlock()
			if strings.Count(plain, secret) != 1 || !strings.Contains(plain, "DEBUG password="+secret) {
				t.Fatal("password echoed outside deliberate debug output")
			}
			params.Data = nil
			screen, err = c.TerminalRead(t.Context(), params, false)
			if err != nil || screen.Screen == nil {
				t.Fatal(err)
			}
			safe := strings.Join(screen.Screen.Lines, "\n")
			if strings.Contains(safe, secret) || !strings.Contains(safe, "AUTH_FAIL code:401") || !strings.Contains(safe, "prompt complete") {
				t.Fatal("AI lost diagnostic or saw debug credential", safe)
			}
		})
	}
}

// Run real installed vim/less in an isolated HOME and PTY. Top's dynamic
// refresh/scroll layout remains covered by the deterministic VT fixture.
func TestPrivacyAcceptanceRealFullScreenPTY(t *testing.T) {
	for _, app := range []string{"vim", "less"} {
		t.Run(app, func(t *testing.T) {
			binary, err := exec.LookPath(app)
			if err != nil {
				t.Skip("full-screen executable unavailable")
			}
			c := securityCore(t)
			term, h := attachTestTerminal(t, c, "auto", false)
			cfg := store.DefaultPrivacy()
			cfg.Mode = "rules"
			if _, err := c.SaveAppPrivacy(cfg); err != nil {
				t.Fatal(err)
			}
			token := strings.Repeat("v", 64)
			attached, err := c.TerminalAttach(t.Context(), protocol.TerminalAttachParams{ID: term.view.ID, Mode: "control", Caller: "privacy-test", SessionID: app, SessionToken: token})
			if err != nil || attached.Terminal == nil {
				t.Fatal(err)
			}
			params := protocol.TerminalParams{ID: term.view.ID, Caller: "privacy-test", SessionToken: token, InputLease: attached.Terminal.InputLease, WriteEpoch: attached.Terminal.WriteEpoch}
			secret := "FixtureFullScreenSecret159"
			home := t.TempDir()
			name := filepath.Join(home, "config.env")
			content := "VIEW status:200\nPASSWORD=" + secret + "\n"
			for i := 0; i < 60; i++ {
				content += fmt.Sprintf("line %d port:8080\n", i)
			}
			content += "TAIL status:200\n"
			if err := os.WriteFile(name, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			invocation := `stty rows 24 cols 80; "$FIXTURE_APP" -Nu NONE -n -i NONE -R "$FIXTURE_FILE"; printf '\r\nAPP_EXIT status:200\r\n'`
			if app == "less" {
				invocation = `stty rows 24 cols 80; "$FIXTURE_APP" -R "$FIXTURE_FILE"; printf '\r\nAPP_EXIT status:200\r\n'`
			}
			cmd := exec.CommandContext(ctx, "/usr/bin/script", "-q", "/dev/null", "/bin/sh", "-c", invocation)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "TERM=xterm-256color", "HOME=" + home, "FIXTURE_APP=" + binary, "FIXTURE_FILE=" + name, "LESSHISTFILE=/dev/null", "LESSSECURE=1"}
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			cmd.Stdout, cmd.Stderr = writer, writer
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { cancel(); input.Close(); _ = cmd.Process.Kill() }()
			term.stdin = input
			updates := make(chan struct{}, 1)
			copied := make(chan error, 1)
			go func() {
				var failure error
				buf := make([]byte, 4096)
				for {
					n, err := reader.Read(buf)
					if n > 0 {
						if e := term.model.Append(buf[:n]); e != nil {
							failure = e
							break
						}
						select {
						case updates <- struct{}{}:
						default:
						}
					}
					if err != nil {
						if err != io.EOF {
							failure = err
						}
						break
					}
				}
				copied <- failure
			}()
			observe := func(expected string) {
				t.Helper()
				for {
					plain := strings.Join(term.model.Snapshot().Lines, "\n")
					if strings.Contains(plain, expected) {
						break
					}
					select {
					case <-ctx.Done():
						t.Fatal("full-screen state unavailable", app, expected)
					case <-updates:
					}
				}
				screen, err := c.TerminalRead(t.Context(), params, false)
				if err != nil || screen.Screen == nil {
					t.Fatal(err)
				}
				safe := strings.Join(screen.Screen.Lines, "\n")
				if strings.Contains(safe, secret) || !strings.Contains(safe, expected) {
					t.Fatal("full-screen diagnostic lost or credential exposed", safe)
				}
			}
			send := func(data string) {
				t.Helper()
				params.Data = []byte(data)
				if _, err := c.TerminalInput(params, false); err != nil {
					t.Fatal(err)
				}
			}
			observe("VIEW status:200")
			send("/PASSWORD\r")
			observe("PASSWORD=")
			// Search and end-of-file navigation exercise redraws and scrolling.
			send("G")
			observe("TAIL status:200")
			if app == "vim" {
				send("\x1b:q!\r")
			} else {
				send("q")
			}
			if err := cmd.Wait(); err != nil {
				t.Fatal("full-screen program failed", err)
			}
			writer.Close()
			if err := <-copied; err != nil {
				t.Fatal(err)
			}
			observe("APP_EXIT status:200")
			if _, _, err := c.privacyState.privacyMapper.Restore(c.snapshotPrivacy(h.ID).engine.Text("PASSWORD="+secret), h.ID, 8192); err != nil {
				t.Fatal(err)
			}
		})
	}
}
