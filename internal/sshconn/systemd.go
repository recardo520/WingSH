package sshconn

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"

	"wingsh/internal/protocol"
)

type SystemdScope struct {
	User         bool
	Unit, Cgroup string
	result       string
	exitCode     *int
}

func (s *SystemdScope) manager() string {
	if s.User {
		return "/usr/bin/systemctl --user"
	}
	return "/usr/bin/systemctl"
}

func (c *Connection) ControlFixed(ctx context.Context, command string, max int) ([]byte, error) {
	return c.controlInput(ctx, command, nil, max)
}

func (c *Connection) controlInput(ctx context.Context, command string, input []byte, max int) ([]byte, error) {
	session, release, err := c.ControlSession(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	out, stderr := &limitBuffer{max: max}, &limitBuffer{max: 4096}
	session.Stdout, session.Stderr = out, stderr
	session.Stdin = bytes.NewReader(input)
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		session.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, stderr.String())
	}
	return out.Bytes(), nil
}

// The probe runs /bin/true only. Its failure never says anything about a user
// command, because no user payload has been sent at this point.
func (c *Connection) ProbeSystemd(ctx context.Context, task string) (*SystemdScope, string) {
	if !strings.HasPrefix(c.Platform, "linux/") {
		return nil, "此平台使用普通 SSH exec"
	}
	if !strings.HasPrefix(task, "task_") || strings.ContainsAny(task, " /\x00\r\n'") {
		return nil, "任务标识无效"
	}
	scope := &SystemdScope{User: c.User != "root", Unit: "wingsh-" + task + ".service"}
	prefix := "/usr/bin/systemd-run"
	if scope.User {
		prefix += " --user"
	}
	probe := prefix + " --quiet --wait --pipe --collect --expand-environment=no --unit=" + Quote("wingsh-probe-"+task) + " --property=Type=exec --property=RuntimeMaxSec=2s --property=KillMode=control-group --property=TimeoutStopSec=5s -- /bin/true"
	_, err := c.ControlFixed(ctx, probe, 4096)
	if err != nil {
		return nil, "systemd 预检不可用，采用普通 SSH exec；取消后进程树状态可能未知"
	}
	return scope, ""
}

func (s *SystemdScope) Command(x protocol.Execution, command string) string {
	prefix := "/usr/bin/systemd-run"
	if s.User {
		prefix += " --user"
	}
	// The command is one literal argument; systemd's own $ expansion is disabled.
	return prefix + " --quiet --wait --pipe --expand-environment=no --unit=" + Quote(s.Unit) +
		" --property=Type=exec --property=RuntimeMaxSec=" + strconv.FormatInt(x.RunTimeoutMS, 10) + "ms --property=KillMode=control-group --property=TimeoutStopSec=5s -- /bin/sh -c " + Quote(command)
}

func (c *Connection) SystemdState(ctx context.Context, s *SystemdScope) (map[string]string, error) {
	b, err := c.ControlFixed(ctx, s.manager()+" show --no-pager --property=LoadState,ActiveState,ControlGroup,ExecMainCode,ExecMainStatus,Result -- "+Quote(s.Unit), 8192)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			m[k] = v
		}
	}
	if m["ActiveState"] == "" {
		return nil, protocol.Fail("PROTOCOL_MISMATCH", "systemd 未返回可核验状态")
	}
	if cg := m["ControlGroup"]; strings.HasPrefix(cg, "/") && cg != "/" && path.Clean(cg) == cg && !strings.ContainsAny(cg, "\x00\r\n") {
		s.Cgroup = cg
	}
	// Cache terminal evidence before stop/GC can unload the transient unit.
	// Active units expose default success/zero fields which prove no exit.
	completed := m["Result"] != "" && m["Result"] != "success" || m["ExecMainCode"] == "1" || m["ExecMainCode"] == "2" || m["ExecMainCode"] == "3"
	if completed && m["LoadState"] == "loaded" && (m["ActiveState"] == "inactive" || m["ActiveState"] == "failed") && s.result == "" {
		s.result = m["Result"]
		if m["ExecMainCode"] == "1" {
			if n, e := strconv.Atoi(m["ExecMainStatus"]); e == nil && n >= 0 && n <= 255 {
				s.exitCode = &n
			}
		}
	}
	return m, nil
}

func (c *Connection) StopSystemd(ctx context.Context, s *SystemdScope) error {
	_, err := c.ControlFixed(ctx, s.manager()+" stop -- "+Quote(s.Unit), 4096)
	return err
}

func (c *Connection) SystemdCleared(ctx context.Context, s *SystemdScope) (*bool, *int, string, error) {
	m, err := c.SystemdState(ctx, s)
	if err != nil {
		return nil, s.exitCode, s.result, err
	}
	if m["ActiveState"] != "inactive" && m["ActiveState"] != "failed" || s.Cgroup == "" {
		return nil, s.exitCode, s.result, nil
	}
	// A known cgroup path is required. Merely not finding a unit is not evidence
	// that its descendants have exited. Inspect every descendant cgroup as well.
	dir := "/sys/fs/cgroup" + s.Cgroup
	parent := path.Dir(dir)
	command := "test -r /sys/fs/cgroup/cgroup.controllers || exit 1; if [ -d " + Quote(dir) + " ]; then /usr/bin/find " + Quote(dir) + " -name cgroup.procs -exec /bin/cat '{}' +; elif [ -r " + Quote(parent) + " ] && [ -x " + Quote(parent) + " ]; then printf empty; else exit 1; fi"
	b, err := c.ControlFixed(ctx, command, 128<<10)
	if err != nil {
		return nil, s.exitCode, s.result, err
	}
	if strings.TrimSpace(string(b)) == "empty" || strings.TrimSpace(string(b)) == "" {
		cleared := true
		return &cleared, s.exitCode, s.result, nil
	}
	cleared := false
	return &cleared, s.exitCode, s.result, nil
}

// Call only after terminal evidence has been durably saved locally.
func (c *Connection) ReleaseSystemd(ctx context.Context, s *SystemdScope) error {
	m, err := c.SystemdState(ctx, s)
	if err != nil {
		return err
	}
	if m["LoadState"] == "not-found" || m["ActiveState"] == "inactive" {
		return nil
	}
	if m["ActiveState"] != "failed" {
		return protocol.Fail("RESOURCE_BUSY", "systemd unit 尚未退出，保留远端状态以便核验")
	}
	_, err = c.ControlFixed(ctx, s.manager()+" reset-failed -- "+Quote(s.Unit), 4096)
	if err != nil {
		// A failed transient unit can be collected between show and reset-failed.
		if state, checkErr := c.SystemdState(ctx, s); checkErr == nil && (state["LoadState"] == "not-found" || state["ActiveState"] == "inactive") {
			return nil
		}
	}
	return err
}
