package core

import (
	"bytes"
	"io"
	"strings"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
)

// Only an exact, fresh prompt at the very beginning of stderr may trigger a
// password. Banners, a different PAM conversation and repeat prompts never do.
type sudoPrompt struct {
	marker       []byte
	matched      int
	done         bool
	stderr       io.Writer
	stdin        io.WriteCloser
	authenticate func(io.Writer) error
}

func (w *sudoPrompt) Write(b []byte) (int, error) {
	if w.done {
		return w.stderr.Write(b)
	}
	n := min(len(b), len(w.marker)-w.matched)
	if n != len(b) || !bytes.Equal(b, w.marker[w.matched:w.matched+n]) {
		w.done = true
		if err := w.stdin.Close(); err != nil {
			return 0, err
		}
		if _, err := w.stderr.Write(w.marker[:w.matched]); err != nil {
			return 0, err
		}
		return w.stderr.Write(b)
	}
	w.matched += n
	if w.matched < len(w.marker) {
		return len(b), nil
	}
	w.done = true
	err := w.authenticate(w.stdin)
	closeErr := w.stdin.Close()
	if err != nil {
		return 0, err
	}
	if closeErr != nil {
		return 0, closeErr
	}
	return len(b), nil
}

func (c *Core) prepareSudo(t *task, session *ssh.Session) (string, error) {
	v := t.secretUse
	if v == nil || v.Command != t.script || v.verifyTask(t) != nil {
		return "", secretDenied()
	}
	command, ok := strings.CutPrefix(t.script, "sudo -u root -- ")
	if !ok || protocol.ValidateSudo(v.Environment, t.execution.SudoSecret, command) != nil {
		return "", secretDenied()
	}
	in, err := session.StdinPipe()
	if err != nil {
		return "", err
	}
	prompt := protocol.ID("wingsh")
	session.Stderr = &sudoPrompt{stdin: in, stderr: session.Stderr, marker: []byte(prompt), authenticate: func(dst io.Writer) error { return c.sendSudoPassword(t, dst) }}
	// No PTY, shell script input, environment overrides or timestamp reuse.
	// Only validated, non-interactive systemctl argv can follow the separator.
	return "/usr/bin/sudo -k -S -p " + prompt + " -u root -- " + command, nil
}

// Called under the host gate, both at dispatch and again at the prompt.
func (c *Core) checkSudoTask(t *task) error {
	v := t.secretUse
	if v == nil || len(v.Refs) != 1 || v.Command != t.script || v.Refs[0].Key != t.execution.SudoSecret || v.verifyTask(t) != nil {
		return secretDenied()
	}
	host := t.job.HostID
	trust, err := c.secretTrust(v.Workspace, host)
	if err != nil || trust != v.Trust {
		return secretDenied()
	}
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	review, err := v.requiresReview(s.catalog, host, false)
	if err != nil || review && !t.secretApproved || s.locked() || s.filter(host) == nil {
		return secretDenied()
	}
	return nil
}

func (c *Core) sendSudoPassword(t *task, dst io.Writer) error {
	host := t.job.HostID
	unlock := c.lockHostPath(host)
	defer unlock()
	if err := c.checkTaskWorkspace(t); err != nil {
		return err
	}
	if err := c.checkSudoTask(t); err != nil {
		return err
	}
	c.mu.Lock()
	valid := !c.closed && t.job.State == "running" && !t.finalizing && c.trustMatches(t) && c.grantAllows(t) && (t.secretApproved || t.job.ApprovalGrantID != "" || c.hostState.hosts[host].Policy == "auto")
	c.mu.Unlock()
	if !valid {
		return secretDenied()
	}
	s := &c.secrets
	s.mu.Lock()
	a, err := s.cipher()
	e := s.catalog.find(t.secretUse.Workspace, t.secretUse.Environment, t.execution.SudoSecret)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if e == nil {
		return secretDenied()
	}
	b, err := e.open(a)
	if err != nil {
		return err
	}
	defer clear(b)
	if len(b) == 0 || len(b) > 255 || bytes.ContainsAny(b, "\r\n\x00") {
		return protocol.Fail("INVALID_ARGUMENT", "sudo 认证仅支持单行密码，最多 255 字节")
	}
	line := append(b, '\n')
	defer clear(line)
	n, err := dst.Write(line)
	if err != nil || n != len(line) {
		return protocol.Fail("CONNECTION_UNAVAILABLE", "sudo 认证通道写入失败")
	}
	return nil
}
