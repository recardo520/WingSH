package cli

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

type sessionContext struct {
	Host       string `json:"host"`
	Connection string `json:"connection"`
	Terminal   string `json:"terminal"`
	WriteEpoch uint64 `json:"write_epoch,omitempty"`
	InputLease string `json:"input_lease"`
}

func validSessionName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// Session overrides select a conversation, not the tool that launched us.
// Keep the original hash and precedence; never send the raw conversation ID.
func resolveAgentContext() (session, caller string) {
	session = strings.TrimSpace(os.Getenv("WINGSH_SESSION"))
	for _, source := range []struct{ key, tool string }{
		{"CODEX_THREAD_ID", "codex"},
		{"CLAUDE_SESSION_ID", "claude-code"},
		{"CURSOR_SESSION_ID", "cursor"},
		{"OPENCODE_SESSION_ID", "opencode"},
		{"ANTIGRAVITY_CONVERSATION_ID", "antigravity"},
	} {
		val := strings.TrimSpace(os.Getenv(source.key))
		if val == "" {
			continue
		}
		if caller != "" {
			// Nested tools can inherit another agent's environment.
			return session, "unspecified"
		}
		caller = source.tool
		if session == "" {
			sum := sha256.Sum256([]byte(source.key + "=" + val))
			session = "agent-" + hex.EncodeToString(sum[:16])
		}
	}
	if caller == "" {
		caller = "unspecified"
	}
	return session, caller
}
func (c *cli) sessionPath() string { return filepath.Join(c.dir, "cli-sessions", c.session+".json") }
func (c *cli) loadSession() (sessionContext, error) {
	var s sessionContext
	path := c.sessionPath()
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if !info.Mode().IsRegular() {
		return s, fmt.Errorf("Session file must be a private regular file (0600): %s", path)
	}
	if err = checkSessionPermissions(path, info); err != nil {
		return s, err
	}
	f, err := os.Open(path)
	if err != nil {
		return s, err
	}
	defer f.Close()
	b, err := readInput(f, 16<<10)
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("Invalid session file: %w", err)
	}
	return s, nil
}
func (c *cli) saveSession(s sessionContext) error {
	// Stateless queries must not publish a context that another conversation can inherit.
	if c.anonymousSession {
		return nil
	}
	dir := filepath.Dir(c.sessionPath())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("cli-sessions must be a private directory, not a symlink")
	}
	if err = secureSessionPath(dir, true); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	// Only session metadata uses an atomic replacement. Remote stdin never
	// touches disk, and a pre-existing symlink cannot redirect the lease write.
	f, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = secureSessionPath(f.Name(), false); err != nil {
		f.Close()
		return err
	}
	if n, writeErr := f.Write(b); writeErr != nil {
		f.Close()
		return writeErr
	} else if n != len(b) {
		f.Close()
		return io.ErrShortWrite
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), c.sessionPath())
}
func contextValue(value string, explicit bool, env, saved string) string {
	if explicit {
		return value
	}
	if value, ok := os.LookupEnv(env); ok {
		return value
	}
	return saved
}
func (c *cli) terminalContext(id string, explicit bool, lease string, leaseExplicit bool) (sessionContext, error) {
	s, err := c.loadSession()
	if err != nil {
		return s, err
	}
	selected := contextValue(id, explicit, "WINGSH_TERMINAL", s.Terminal)
	// Neither a lease nor its observed epoch transfers to another terminal.
	savedLease := ""
	if selected == s.Terminal {
		savedLease = s.InputLease
	} else {
		s.WriteEpoch = 0
	}
	s.Terminal = selected
	s.InputLease = contextValue(lease, leaseExplicit, "WINGSH_INPUT_LEASE", savedLease)
	if s.Terminal == "" {
		if explicit || c.sessionToken == "" || s.InputLease != "" {
			return s, invalid("No terminal selected; request access in Desktop or use term open")
		}
		if err = c.ensureWorkspace(); err != nil {
			return s, err
		}
		var v protocol.TerminalView
		if err = c.call("terminals.session", protocol.TerminalParams{WorkspaceID: c.workspaceID()}, &v, 10*time.Second); err != nil {
			return s, err
		}
		if err = c.checkHostScope(v.HostID); err != nil {
			return s, err
		}
		// Preserve the observation fence: selecting metadata is not reading the
		// current screen, and never authorizes replaying the pending input.
		s = sessionContext{Host: v.HostID, Connection: v.ConnectionID, Terminal: v.ID}
	}
	return s, nil
}
func (c *cli) clearLease(id, lease string) error {
	s, err := c.loadSession()
	if err != nil {
		return err
	}
	if s.Terminal == id && s.InputLease == lease {
		s.InputLease = ""
		return c.saveSession(s)
	}
	return nil
}
func (c *cli) clearConnection(id string) error {
	s, err := c.loadSession()
	if err != nil {
		return err
	}
	if s.Connection == id {
		s.Connection, s.Terminal, s.InputLease = "", "", ""
		return c.saveSession(s)
	}
	return nil
}
func readInput(in io.Reader, max int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(in, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > max {
		return nil, invalid(fmt.Sprintf("Input exceeds limit (%d bytes)", max))
	}
	return b, nil
}
func (c *cli) readFile(path string, max int) ([]byte, error) {
	if path == "-" {
		return readInput(c.in, max)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid(fmt.Sprintf("Cannot read input file: %v", err))
	}
	defer f.Close()
	b, err := readInput(f, max)
	if err != nil {
		return nil, err
	}
	return b, nil
}
func nonemptyInput(b []byte) error {
	if len(b) == 0 {
		return invalid("Input cannot be empty")
	}
	return nil
}

// Publish a complete bearer atomically: concurrent invocations cannot read a
// partially written token and changing terminal context never rotates identity.
func (c *cli) ensureSessionIdentity() error {
	dir := filepath.Dir(c.sessionPath())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := secureSessionPath(dir, true); err != nil {
		return err
	}
	name := filepath.Join(dir, c.session+".token")
	if _, err := os.Lstat(name); errors.Is(err, os.ErrNotExist) {
		b := make([]byte, 32)
		if _, err = rand.Read(b); err != nil {
			return err
		}
		f, err := os.CreateTemp(dir, ".identity-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		if _, err = f.WriteString(hex.EncodeToString(b)); err != nil {
			f.Close()
			return err
		}
		if err = f.Close(); err != nil {
			return err
		}
		if err = os.Link(f.Name(), name); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := secureSessionPath(name, false); err != nil {
		return err
	}
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 129))
	if err != nil {
		return err
	}
	if len(b) != 64 {
		return errors.New("Corrupt CLI session credentials; check the session in Desktop")
	}
	if _, err = hex.DecodeString(string(b)); err != nil {
		return errors.New("Malformed CLI session credentials")
	}
	c.sessionToken = string(b)
	return nil
}
