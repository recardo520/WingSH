package core

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

func TestAgentlessSystemdKillsDescendantsWithFullDataBudget(t *testing.T) {
	if os.Getenv("WINGSH_SYSTEMD_INTEGRATION") != "1" {
		t.Skip("requires isolated Linux systemd container")
	}
	h := startSFTPLoopbackWithExec(t, "auto", 2, func(command string, ch ssh.Channel) uint32 {
		cmd := exec.Command("/bin/sh", "-c", command)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
		err := cmd.Run()
		if err == nil {
			return 0
		}
		if e, ok := err.(*exec.ExitError); ok {
			return uint32(e.ExitCode())
		}
		return 127
	})
	// This fixture's local executor is root inside the disposable container.
	h.remote.User = "root"
	pidFile := filepath.Join(h.remoteHome, "grandchild.pid")
	script := "/bin/sh -c 'sleep 60 & echo $! > \"$PID_FILE\"; wait' & wait"
	j, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "systemd-tree", Script: script, Env: map[string]string{"PID_FILE": pidFile}, RunTimeoutMS: 20000}, "test")
	if err != nil {
		t.Fatal(err)
	}
	var pid int
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		b, e := os.ReadFile(pidFile)
		if e == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			if pid > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		h.core.mu.Lock()
		done, _ := h.core.job(j.ID)
		h.core.mu.Unlock()
		t.Fatal("systemd command never started", done)
	}
	if _, err = h.core.Cancel(j.ID, true); err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, h.core, j.ID)
	if done.ExecEvidence == nil || done.ExecEvidence.Supervisor != "systemd" || !done.ExecEvidence.StopRequested || done.ExecEvidence.StopSucceeded == nil || !*done.ExecEvidence.StopSucceeded || done.ExecEvidence.ProcessTreeCleared == nil || !*done.ExecEvidence.ProcessTreeCleared || done.State != "cancelled" {
		t.Fatalf("%+v evidence=%+v", done, done.ExecEvidence)
	}
	if _, err = os.Stat("/proc/" + strconv.Itoa(pid)); !os.IsNotExist(err) {
		t.Fatal("grandchild survived cancellation", pid, err)
	}
}

func TestAgentlessSystemdRemoteRuntimeLimit(t *testing.T) {
	if os.Getenv("WINGSH_SYSTEMD_INTEGRATION") != "1" {
		t.Skip("requires isolated Linux systemd container")
	}
	h := startSFTPLoopbackWithExec(t, "auto", 2, func(command string, ch ssh.Channel) uint32 {
		cmd := exec.Command("/bin/sh", "-c", command)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
		if err := cmd.Run(); err != nil {
			if e, ok := err.(*exec.ExitError); ok {
				return uint32(e.ExitCode())
			}
			return 127
		}
		return 0
	})
	h.remote.User = "root"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	scope, message := h.remote.ProbeSystemd(ctx, protocol.ID("task"))
	if scope == nil {
		t.Fatal(message)
	}
	defer h.remote.ReleaseSystemd(context.Background(), scope)
	pidFile := filepath.Join(h.remoteHome, "runtime-child.pid")
	x := protocol.Execution{Interpreter: "/bin/sh", InterpreterArgs: []string{"-s"}, Cwd: "/", Env: []string{"PATH=/usr/bin:/bin", "PID_FILE=" + pidFile}, RunTimeoutMS: 300}
	command, input, err := sshconn.StdinExec(x, "sleep 60 & echo $! > \"$PID_FILE\"; wait")
	if err != nil {
		t.Fatal(err)
	}
	session, release, err := h.remote.Session(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	session.Stdin = strings.NewReader(input)
	session.Stdout, session.Stderr = io.Discard, io.Discard
	done := make(chan error, 1)
	go func() { done <- session.Run(scope.Command(x, command)) }()
	select {
	case err = <-done:
		if err == nil {
			t.Fatal("remote runtime limit did not terminate the command")
		}
	case <-ctx.Done():
		session.Close()
		t.Fatal("remote runtime limit required a local cancellation")
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		t.Fatal(string(data), err)
	}
	if _, err = os.Stat("/proc/" + strconv.Itoa(pid)); !os.IsNotExist(err) {
		t.Fatal("remote runtime limit left a child", pid, err)
	}
}

func TestAgentlessSystemdCoreRemoteTimeout(t *testing.T) {
	if os.Getenv("WINGSH_SYSTEMD_INTEGRATION") != "1" {
		t.Skip("requires isolated Linux systemd container")
	}
	var pidFile string
	h := startSFTPLoopbackWithExec(t, "auto", 2, func(command string, ch ssh.Channel) uint32 {
		// The isolated server imposes an earlier deadline than Core's timer,
		// exercising a remote timeout arriving as a normal SSH completion.
		command = strings.Replace(command, "RuntimeMaxSec=20000ms", "RuntimeMaxSec=1000ms", 1)
		if strings.Contains(command, " show ") {
			// Synchronize the first observation with actual command startup so
			// this test also verifies cleanup of a known cgroup path.
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(pidFile); err == nil {
					break
				}
				time.Sleep(time.Millisecond)
			}
		}
		cmd := exec.Command("/bin/sh", "-c", command)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
		if err := cmd.Run(); err != nil {
			if e, ok := err.(*exec.ExitError); ok {
				return uint32(e.ExitCode())
			}
			return 127
		}
		return 0
	})
	h.remote.User = "root"
	pidFile = filepath.Join(h.remoteHome, "core-runtime-child.pid")
	start := time.Now()
	j, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "core-remote-runtime", Script: "sleep 60 & echo $! > \"$PID_FILE\"; wait", Env: map[string]string{"PID_FILE": pidFile}, RunTimeoutMS: 20000}, "test")
	if err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, h.core, j.ID)
	e := done.ExecEvidence
	if time.Since(start) >= 15*time.Second || done.TerminationReason != "timeout" || done.State != "cancelled" || done.RemoteExitCode != nil || e == nil || e.UnitResult != "timeout" || e.CommandExitCode != nil || e.StopRequested || e.ProcessTreeCleared == nil || !*e.ProcessTreeCleared {
		t.Fatalf("job=%+v evidence=%+v", done, e)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		t.Fatal(string(data), err)
	}
	if _, err := os.Stat("/proc/" + strconv.Itoa(pid)); !os.IsNotExist(err) {
		t.Fatal("remote timeout left a child", pid, err)
	}
}

func TestAgentlessSystemdCoreExitAndRelease(t *testing.T) {
	if os.Getenv("WINGSH_SYSTEMD_INTEGRATION") != "1" {
		t.Skip("requires isolated Linux systemd container")
	}
	for _, code := range []int{0, 7} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			h := startSFTPLoopbackWithExec(t, "auto", 2, func(command string, ch ssh.Channel) uint32 {
				cmd := exec.Command("/bin/sh", "-c", command)
				cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
				if err := cmd.Run(); err != nil {
					if e, ok := err.(*exec.ExitError); ok {
						return uint32(e.ExitCode())
					}
					return 127
				}
				return 0
			})
			h.remote.User = "root"
			j, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "systemd-exit", Script: "exit " + strconv.Itoa(code)}, "test")
			if err != nil {
				t.Fatal(err)
			}
			waitJob(t, h.core, j.ID)
			deadline := time.Now().Add(5 * time.Second)
			var done protocol.Job
			for {
				h.core.mu.Lock()
				done, err = h.core.job(j.ID)
				busy := h.core.jobState.tasks[j.ID] != nil && h.core.jobState.tasks[j.ID].busy
				h.core.mu.Unlock()
				if !busy {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("systemd cleanup did not finish")
				}
				time.Sleep(5 * time.Millisecond)
			}
			e := done.ExecEvidence
			wantState := "succeeded"
			if code != 0 {
				wantState = "failed"
			}
			if err != nil || done.State != wantState || done.TerminationReason != "natural" || e == nil || e.Supervisor != "systemd" || e.Message != "" {
				t.Fatalf("job=%+v evidence=%+v err=%v", done, e, err)
			}
			if code != 0 && (e.CommandExitCode == nil || *e.CommandExitCode != code) {
				t.Fatal("nonzero command evidence lost", e)
			}
			if done.RemoteExitCode == nil != (e.CommandExitCode == nil) || done.RemoteExitCode != nil && *done.RemoteExitCode != *e.CommandExitCode {
				t.Fatal("inconsistent exit evidence", done, e)
			}
			if done.RemoteExitCode != nil && *done.RemoteExitCode != code {
				t.Fatal("wrapper exit code leaked", done, e)
			}
		})
	}
}
