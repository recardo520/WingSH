package cli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/workspacepath"
)

func (c *cli) ensureWorkspace() error {
	if c.workspaceResolved {
		return nil
	}
	if err := c.resolveWorkspace(c.workspaceExplicit); err != nil {
		return err
	}
	c.workspaceResolved = true
	return nil
}

func (c *cli) resolveWorkspace(explicit bool) error {
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("获取工作区当前目录失败: %w", err)
	}
	cwd, err = workspacepath.Normalize(cwd)
	if err != nil {
		return fmt.Errorf("规范化工作区当前目录失败: %w", err)
	}
	deadline := time.NewTimer(2 * time.Minute)
	defer deadline.Stop()
	announced := false
	for {
		var result protocol.WorkspaceAccessResult
		if err = c.call("workspaces.resolve", protocol.WorkspaceAccessParams{Directory: cwd}, &result, 10*time.Second); err != nil {
			return err
		}
		if result.State == "approved" && result.Workspace != nil {
			c.workspace = result.Workspace
			c.workspaceHosts = make(map[string]bool, len(c.workspace.HostIDs))
			for _, id := range c.workspace.HostIDs {
				c.workspaceHosts[id] = true
			}
			break
		}
		if result.State != "pending" {
			return protocol.Fail("PROTOCOL_MISMATCH", "核心未返回有效的项目授权状态")
		}
		if !announced {
			fmt.Fprintln(c.errOut, "wait_for=workspace_approval 等待 WingSH 桌面授权：请在「AI 审批 → 待处理 → 会话授权」中选择项目。等待期间批准将继续原操作，请勿重复提交。")
			announced = true
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-c.ctx.Done():
			timer.Stop()
			return c.ctx.Err()
		case <-deadline.C:
			timer.Stop()
			return protocol.Fail("WORKSPACE_AUTHORIZATION_REQUIRED", "项目授权等待已结束；本次操作未提交，不会自动继续，请在桌面核对会话状态")
		case <-timer.C:
		}
	}
	value := c.workspaceName
	if !explicit && !c.all {
		value = os.Getenv("WINGSH_WORKSPACE")
	}
	if explicit || value != "" {
		if value != c.workspace.ID && value != c.workspace.Name {
			return protocol.Fail("WORKSPACE_ACCESS_DENIED", "指定项目不在此 AI 会话的授权范围内，请在 WingSH 桌面授予项目访问权限")
		}
	}
	return c.announceWorkspace()
}

func (c *cli) announceWorkspace() error {
	if c.workspace != nil && !c.json {
		_, err := fmt.Fprintln(c.errOut, "workspace="+c.workspace.Name)
		return err
	}
	return nil
}

func (c *cli) workspaceID() string {
	if c.workspace != nil {
		return c.workspace.ID
	}
	return ""
}

func (c *cli) hostInScope(id string) bool {
	return c.workspace == nil || c.workspaceHosts[id]
}

func (c *cli) scopeError() error {
	return protocol.Fail("WORKSPACE_ACCESS_DENIED", "当前项目 "+c.workspace.Name+" 中找不到目标主机；跨项目访问须在 WingSH 桌面授权")
}

func (c *cli) checkHostScope(id string) error {
	if !c.hostInScope(id) {
		return c.scopeError()
	}
	return nil
}

func (c *cli) checkTerminalScope(id string) error {
	if err := c.ensureWorkspace(); err != nil {
		return err
	}
	if c.workspace == nil {
		return nil
	}
	items, err := listAll[protocol.TerminalView](c, "terminals.list", protocol.ListParams{Archive: "all"})
	if err != nil {
		return err
	}
	for _, t := range items {
		if t.ID == id {
			return c.checkHostScope(t.HostID)
		}
	}
	// A terminal may grant writing without exposing its screen in the list.
	// Resolve only the current session's private binding and recheck scope.
	if c.sessionToken != "" {
		var v protocol.TerminalView
		err := c.call("terminals.session", protocol.TerminalParams{ID: id, WorkspaceID: c.workspaceID()}, &v, 10*time.Second)
		if err == nil {
			if v.ID != id {
				return protocol.Fail("PROTOCOL_MISMATCH", "终端状态与指定目标不一致")
			}
			return c.checkHostScope(v.HostID)
		}
		var failure *protocol.Error
		if !errors.As(err, &failure) || failure.Code != "NOT_FOUND" && failure.Code != "PERMISSION_DENIED" {
			return err
		}
	}
	return protocol.Fail("NOT_FOUND", "终端不存在或不可访问")
}

func (c *cli) listWorkspaces() error {
	if err := c.ensureWorkspace(); err != nil {
		return err
	}
	items, err := listAll[protocol.Workspace](c, "workspaces.list", protocol.ListParams{})
	if err != nil {
		return err
	}
	return c.emit(items, func() error {
		for _, w := range items {
			if _, err := fmt.Fprintf(c.out, "%s\t%s\t%s\thosts=%d\n", w.Name, w.ID, w.LocalPath, len(w.HostIDs)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (c *cli) checkJobScope(id string) error {
	if err := c.ensureWorkspace(); err != nil {
		return err
	}
	if c.workspace == nil {
		return nil
	}
	var job protocol.Job
	if err := c.call("jobs.status", protocol.ListParams{ID: id, WorkspaceID: c.workspaceID()}, &job, 10*time.Second); err != nil {
		return err
	}
	return c.checkHostScope(job.HostID)
}
