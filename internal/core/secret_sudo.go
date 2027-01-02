package core

import (
	"bytes"
	"io"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

func (c *Core) prepareSudo(t *task, session *ssh.Session) (string, error) {
	v := t.secretUse
	if v == nil || t.execution.Sudo == nil || v.Command != t.script || v.verifyTask(t) != nil {
		return "", secretDenied()
	}
	spec := *t.execution.Sudo
	if spec.Display() != t.script {
		return "", secretDenied()
	}
	in, err := session.StdinPipe()
	if err != nil {
		return "", err
	}
	prompt, ready := protocol.ID("wingsh-auth"), protocol.ID("wingsh-ready")
	command, payload, err := sshconn.SudoCommand(spec, prompt, ready)
	if err != nil {
		in.Close()
		return "", err
	}
	session.Stderr = &sudoTransport{prompt: []byte(prompt), ready: []byte(ready), stdin: in, stderr: session.Stderr,
		authenticate: func(dst io.Writer) error { return c.sendSudoPassword(t, dst) },
		deliver: func(dst io.Writer) error {
			unlock := c.lockHostPath(t.job.HostID)
			defer unlock()
			if err := c.checkTaskWorkspace(t); err != nil {
				return err
			}
			if err := c.checkSudoTask(t); err != nil {
				return err
			}
			c.mu.Lock()
			valid := !c.closed && t.job.State == "running" && !t.finalizing && c.trustMatches(t) && c.grantAllows(t)
			c.mu.Unlock()
			if !valid {
				return secretDenied()
			}
			n, err := dst.Write(payload)
			if err == nil && n != len(payload) {
				err = io.ErrShortWrite
			}
			return err
		}}
	return command, nil
}

// Password and payload are sent in distinct phases. Only the fixed helper's
// readiness marker permits delivery. The actual program inherits EOF, and can
// never read the authentication pipe or a password left in transport buffers.
type sudoTransport struct {
	prompt, ready, pending []byte
	stdin                  io.WriteCloser
	stderr                 io.Writer
	authenticate, deliver  func(io.Writer) error
	authed, done           bool
	keepOpen               bool
}

func (w *sudoTransport) Write(b []byte) (int, error) {
	if w.done {
		return w.stderr.Write(b)
	}
	n := len(b)
	var startup []byte
	flushStartup := func() error {
		if len(startup) == 0 {
			return nil
		}
		written, err := w.stderr.Write(startup)
		if err == nil && written != len(startup) {
			err = io.ErrShortWrite
		}
		startup = nil
		if err != nil {
			w.stdin.Close()
		}
		return err
	}
	for i, ch := range b {
		w.pending = append(w.pending, ch)
		switch {
		case bytes.Equal(w.pending, w.ready):
			if err := flushStartup(); err != nil {
				return 0, err
			}
			w.done = true
			err := w.deliver(w.stdin)
			var closeErr error
			if !w.keepOpen || err != nil {
				closeErr = w.stdin.Close()
			}
			if err != nil {
				return 0, err
			}
			if closeErr != nil {
				return 0, closeErr
			}
			w.pending = nil
		case !w.authed && bytes.Equal(w.pending, w.prompt):
			if err := flushStartup(); err != nil {
				return 0, err
			}
			w.authed = true
			w.pending = nil
			if err := w.authenticate(w.stdin); err != nil {
				w.stdin.Close()
				return 0, err
			}
		case bytes.HasPrefix(w.ready, w.pending) || !w.authed && bytes.HasPrefix(w.prompt, w.pending):
		default:
			if !w.authed {
				// sudo may print its first-use lecture before the random prompt.
				// Forward that text without releasing credentials or payload, and
				// retain a possible marker prefix across SSH output chunks.
				for len(w.pending) > 0 && !bytes.HasPrefix(w.ready, w.pending) && !bytes.HasPrefix(w.prompt, w.pending) {
					startup = append(startup, w.pending[0])
					w.pending = w.pending[1:]
				}
				continue
			}
			w.done = true
			w.stdin.Close()
			if _, err := w.stderr.Write(w.pending); err != nil {
				return 0, err
			}
			w.pending = nil
		}
		if w.done {
			if _, err := w.stderr.Write(b[i+1:]); err != nil {
				return 0, err
			}
			return n, nil
		}
	}
	if err := flushStartup(); err != nil {
		return 0, err
	}
	return n, nil
}

// Called under the host gate, both at dispatch and again at the prompt.
func (c *Core) checkSudoTask(t *task) error {
	return c.checkSecretTask(t, t.execution.SudoSecret)
}

func (c *Core) checkSecretTask(t *task, key string) error {
	v := t.secretUse
	if v == nil || len(v.Refs) != 1 || v.Command != t.script || v.Refs[0].Key != key || v.verifyTask(t) != nil {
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
