package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

type execOutput struct {
	core   *Core
	task   *task
	stream string
}

func (w execOutput) Write(p []byte) (int, error) {
	// Bound individual events so output readers and archives use bounded buffers.
	for left := p; len(left) > 0; {
		n := min(len(left), 16<<10)
		w.core.appendOutput(w.task, w.stream, left[:n])
		left = left[n:]
	}
	return len(p), nil
}

func (c *Core) runExec(t *task, remote *sshconn.Connection) {
	sudo := t.execution.ExecProtocol == "sudo_v2"
	if sudo != (t.execution.SudoSecret != "") || sudo != (t.execution.Sudo != nil) || !sudo && t.execution.ExecProtocol != "stdin_v1" {
		c.finishExec(t, errors.New("执行协议与执行参数不匹配"), "start_failed", false)
		return
	}
	digest, err := executionDigest(t.host, t.execution, t.script)
	if err != nil || digest != t.job.ExecutionDigest {
		c.finishExec(t, errors.New("执行内容与审批摘要不一致"), "start_failed", false)
		return
	}
	c.mu.Lock()
	err = c.save(t, store.ExecUndispatched, &t.script)
	c.mu.Unlock()
	if err != nil {
		c.finishExec(t, err, "start_failed", false)
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()
	session, release, err := remote.Session(ctx)
	if err != nil {
		c.finishExec(t, err, "start_failed", false)
		return
	}
	defer release()
	defer session.Close()
	session.Stdout = execOutput{c, t, "stdout"}
	session.Stderr = execOutput{c, t, "stderr"}
	script := t.script
	var command string
	if sudo {
		command, err = c.prepareSudo(t, session)
	} else {
		var input string
		command, input, err = sshconn.StdinExec(t.execution, script)
		session.Stdin = strings.NewReader(input)
	}
	if err != nil {
		c.finishExec(t, err, "start_failed", false)
		return
	}
	var scope *sshconn.SystemdScope
	var inspection *inspectionOutput
	if t.execution.Inspection != nil {
		expected, templateErr := sshconn.InspectionScript(remote.Platform, *t.execution.Inspection)
		if templateErr != nil || expected != script {
			err = errors.New("只读巡检模板与审批摘要不一致")
			c.finishExec(t, err, "start_failed", false)
			return
		}
		inspection = &inspectionOutput{}
		session.Stdout = inspection
	}
	evidence := &protocol.ExecEvidence{Supervisor: "ssh"}
	if t.execution.Supervision == "auto_systemd" && t.execution.Inspection == nil {
		probeCtx, stop := context.WithTimeout(ctx, 4*time.Second)
		scope, evidence.Message = remote.ProbeSystemd(probeCtx, t.job.TaskID)
		stop()
		if scope != nil {
			evidence.Supervisor = "systemd"
			evidence.Unit = scope.Unit
			command = scope.Command(t.execution, command)
		}
	}
	c.mu.Lock()
	t.job.ExecEvidence = evidence
	err = c.save(t, "exec_supervision", nil)
	c.mu.Unlock()
	if err != nil {
		c.finishExec(t, err, "storage_failed", false)
		return
	}
	mayHaveStarted, err := c.authorizeAction(t, func() error {
		return sessionAction(ctx, session, func() error { return session.Start(command) })
	})
	if err != nil {
		// A start request may already have created a systemd unit. Never retry
		// through plain exec, even when no reply was received.
		if mayHaveStarted && scope != nil {
			c.collectExecEvidence(t, remote, scope, true)
		}
		c.finishExec(t, err, "start_failed", mayHaveStarted)
		return
	}
	c.mu.Lock()
	t.job.Started = true
	err = c.save(t, "started", nil)
	c.mu.Unlock()
	if err != nil {
		session.Close()
		if scope != nil {
			c.collectExecEvidence(t, remote, scope, true)
		}
		c.finishExec(t, err, "storage_failed", true)
		return
	}
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	timer := time.NewTimer(time.Duration(t.execution.RunTimeoutMS) * time.Millisecond)
	defer timer.Stop()
	if scope != nil {
		stateCtx, stop := context.WithTimeout(c.ctx, 2*time.Second)
		_, _ = remote.SystemdState(stateCtx, scope)
		stop()
	}
	reason := "natural"
	select {
	case err = <-done:
	case <-t.cancel:
		reason = "user"
		err = errors.New("SSH exec 通道已关闭，远端进程状态未知")
	case <-timer.C:
		reason = "timeout"
		err = errors.New("本地运行期限到达，远端进程状态未知")
	case <-c.ctx.Done():
		reason = "app_exit"
		err = c.ctx.Err()
	}
	if reason != "natural" {
		if scope != nil {
			c.collectExecEvidence(t, remote, scope, true)
		}
		session.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	if reason == "natural" && scope != nil {
		c.collectExecEvidence(t, remote, scope, false)
	}
	if inspection != nil {
		output, truncated := inspection.snapshot()
		result := protocol.InspectResult{Kind: t.execution.Inspection.Kind, State: "ok", SampledAt: time.Now().UTC(), Data: output}
		if err == nil {
			var parseErr error
			result.Data, parseErr = sshconn.InspectionData(remote.Platform, *t.execution.Inspection, output)
			if parseErr != nil {
				err, reason = parseErr, "inspection_failed"
			}
		}
		if err != nil {
			result.State = "failed"
			result.Message = err.Error()
			result.Data = nil
			var exit *ssh.ExitError
			if errors.As(err, &exit) && exit.ExitStatus() == 127 {
				result.State = "unsupported"
			}
		}
		if truncated {
			result.Message = "巡检输出已按 128 KiB 上限截断"
		}
		raw, encodeErr := json.Marshal(result)
		if encodeErr != nil {
			err = encodeErr
		} else {
			c.appendOutput(t, "stdout", append(raw, '\n'))
		}
	}
	if c.finishExec(t, err, reason, true) && scope != nil {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
		cleanupErr := remote.ReleaseSystemd(cleanupCtx, scope)
		stop()
		if cleanupErr != nil {
			c.mu.Lock()
			t.job.ExecEvidence.Message = strings.TrimSpace(t.job.ExecEvidence.Message + " systemd 终态已保存，远端 unit 清理未确认")
			_ = c.save(t, "exec_supervision_cleanup", nil)
			c.signalTask(t)
			c.signalDomains(SnapshotDomains{Jobs: true})
			c.mu.Unlock()
		}
	}
}

type inspectionOutput struct {
	mu sync.Mutex
	bytes.Buffer
	truncated bool
}

func (b *inspectionOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	left := (128 << 10) - b.Len()
	if left > 0 {
		_, _ = b.Buffer.Write(p[:min(left, n)])
	}
	b.truncated = b.truncated || n > left
	return n, nil
}

func (b *inspectionOutput) snapshot() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String(), b.truncated
}

func (c *Core) collectExecEvidence(t *task, remote *sshconn.Connection, scope *sshconn.SystemdScope, stopUnit bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var stopSucceeded *bool
	if stopUnit {
		_, _ = remote.SystemdState(ctx, scope)
		e := remote.StopSystemd(ctx, scope)
		ok := e == nil
		stopSucceeded = &ok
	}
	cleared, code, result, err := remote.SystemdCleared(ctx, scope)
	c.mu.Lock()
	defer c.mu.Unlock()
	e := t.job.ExecEvidence
	if e == nil {
		return
	}
	e.StopRequested, e.StopSucceeded, e.ProcessTreeCleared, e.CommandExitCode = stopUnit, stopSucceeded, cleared, code
	e.UnitResult = result
	if err != nil {
		e.Message = strings.TrimSpace(e.Message + " systemd 清理证据不足，远端进程树状态未知")
	}
}

func (c *Core) finishExec(t *task, runErr error, reason string, mayHaveStarted bool) bool {
	// SSH exit status proves the command's exit only, never process-group cleanup.
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.finalizing || (t.job.State != "running" && t.job.State != "preparing" && t.job.State != "cancelling") {
		return false
	}
	next := cloneJobEvidence(t.job)
	t.finalizing = true
	if e := next.ExecEvidence; e != nil && e.Supervisor == "systemd" && e.UnitResult == "timeout" {
		reason = "timeout"
		runErr = errors.New("systemd 远端运行期限到达")
	}
	next.State = "unknown"
	next.TerminationReason = reason

	if reason == "inspection_failed" {
		code := 0
		next.State, next.RemoteExitCode = "failed", &code
	}
	if reason == "natural" {
		var exit *ssh.ExitError
		if runErr == nil {
			code := 0
			next.RemoteExitCode = &code
			next.State = "succeeded"
		} else if errors.As(runErr, &exit) {
			code := exit.ExitStatus()
			if code >= 0 {
				next.RemoteExitCode = &code
				next.State = "failed"
			}
		}
	} else if !mayHaveStarted {
		next.State = "failed"
		if t.job.State == "cancelling" || c.closed || errors.Is(runErr, context.Canceled) {
			next.State = "cancelled"
		}
	}
	if e := next.ExecEvidence; e != nil {
		if e.Supervisor == "ssh" {
			e.CommandExitCode = next.RemoteExitCode
		} else if e.Supervisor == "systemd" {
			// The SSH status belongs to systemd-run, not the user's process.
			next.RemoteExitCode = e.CommandExitCode
		}
		stopped := e.StopSucceeded != nil && *e.StopSucceeded || e.UnitResult == "timeout"
		if (reason == "user" || reason == "timeout" || reason == "app_exit") && e.ProcessTreeCleared != nil && *e.ProcessTreeCleared && stopped {
			next.State = "cancelled"
			next.RemoteExitCode = e.CommandExitCode
		}
	}
	if runErr != nil && next.State == "unknown" {
		next.Error = c.secrets.safeError(protocol.Fail("REMOTE_STATE_UNKNOWN", runErr.Error()))
	} else if runErr != nil && next.State == "failed" {
		// Classify only after resolving the command's status: systemd-run's
		// own exit status is not evidence of the supervised command's exit.
		failure := asError(runErr)
		if reason == "natural" && next.RemoteExitCode != nil && *next.RemoteExitCode > 0 {
			failure = protocol.Fail("REMOTE_EXIT_NONZERO", fmt.Sprintf("Remote command exited with status %d", *next.RemoteExitCode))
		}
		next.Error = c.secrets.safeError(failure)
	}
	c.mu.Unlock()
	c.sealOutput(t, reason == "natural" && next.RemoteExitCode != nil)
	c.mu.Lock()
	saveErr := c.persistJob(t, &next, "finished", nil)
	t.finalizing = false
	c.signalTask(t)
	c.signalDomains(SnapshotDomains{Jobs: true})
	return saveErr == nil
}

var _ io.Writer = execOutput{}
