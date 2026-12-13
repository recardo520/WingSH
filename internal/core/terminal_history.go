package core

import (
	"context"

	"wingsh/internal/protocol"
	vtmodel "wingsh/internal/terminal"
)

// Historical grants are checked against the current host policy. A deleted host
// has no AI read authority; GUI history remains available without a connection.
func (c *Core) archivedTerminalAllowed(v protocol.TerminalView) bool {
	h, ok := c.hostState.hosts[v.HostID]
	return !v.AIHistoryProtected && v.AIAccess != "locked" && ok && h.Policy != "deny" && h.Policy != "" && (v.ReadAllowed || !v.AIAuthorized && h.Policy == "auto" && v.CreatedByAI && v.InputOwner == "ai")
}
func (c *Core) TerminalHistory(p protocol.ListParams) (protocol.Page[protocol.TerminalSession], error) {
	page, err := c.db.TerminalSessions(p)
	if err != nil {
		return page, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range page.Items {
		v := &page.Items[i]
		if t := c.terminalState.terminals[v.Terminal.ID]; t != nil {
			v.Terminal = c.terminalView(t, true)
		} else {
			v.Terminal.State = "closed"
		}
		v.Terminal.InputLease = ""
	}
	return page, nil
}
func (c *Core) TerminalHistoryRead(id string, after uint64, tail bool) (protocol.TerminalHistoryPage, error) {
	return c.db.ReadTerminalHistory(context.Background(), id, after, tail)
}
func (c *Core) PurgeTerminalHistory(id string) error {
	saved, err := c.db.TerminalSession(context.Background(), id)
	if err != nil {
		return err
	}
	unlock := c.lockHostPath(saved.Terminal.HostID)
	defer unlock()
	c.mu.Lock()
	t := c.terminalState.terminals[id]
	active := t != nil && (t.view.State != "closed" || t.history.EndedAt == nil)
	c.mu.Unlock()
	if active || saved.EndedAt == nil {
		return protocol.Fail("RESOURCE_BUSY", "只能删除已经结束且结束记录已保存的终端历史")
	}
	committed, err := c.db.PurgeTerminalSession(id)
	if committed {
		c.mu.Lock()
		c.terminalState.removeLocked(id)
		c.signalDomains(SnapshotDomains{Terminals: true})
		c.mu.Unlock()
	}
	return err
}
func (c *Core) readArchivedTerminal(ctx context.Context, p protocol.TerminalParams, gui bool) (protocol.TerminalRead, error) {
	var result protocol.TerminalRead
	if p.Format != "screen" {
		return result, protocol.Fail("INVALID_ARGUMENT", "历史终端请使用 screen 格式；原始历史在桌面只读回放中查看")
	}
	// terminalRead calls this without c.mu. The final TerminalRead boundary checks
	// policy again after privacy filtering, preventing a stale grant from escaping.
	v, err := c.db.TerminalSession(ctx, p.ID)
	if err != nil {
		return result, err
	}
	c.mu.Lock()
	allowed := gui || c.archivedTerminalAllowed(v.Terminal)
	c.mu.Unlock()
	if !allowed {
		return result, protocol.Fail("PERMISSION_DENIED", "未授予此终端历史的 AI 读取权")
	}
	page, err := c.db.ReadTerminalHistory(ctx, p.ID, 0, true)
	if err != nil {
		return result, err
	}
	if page.Log.State == "pruned" || page.Log.CommittedSeq == 0 {
		return result, protocol.Fail("OUTPUT_NOT_RETAINED", "此终端历史未保存或已按保留规则清理")
	}
	cols, rows := v.Columns, v.Rows
	if page.Screen != nil {
		cols, rows = page.Screen.Columns, page.Screen.Rows
	}
	model, err := vtmodel.NewReplay(cols, rows)
	if err != nil {
		return result, err
	}
	defer model.Close()
	if page.Screen != nil {
		if err = model.Append([]byte(page.Screen.ANSI)); err != nil {
			return result, err
		}
	}
	for {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		for _, ev := range page.Events {
			if ev.Kind == "resize" {
				err = model.Resize(ev.Columns, ev.Rows)
			} else {
				err = model.Append(ev.Data)
			}
			if err != nil {
				return result, err
			}
		}
		if !page.HasMore {
			break
		}
		previous := page.NextAfter
		page, err = c.db.ReadTerminalHistory(ctx, p.ID, previous, false)
		if err != nil {
			return result, err
		}
		if page.Log.State == "pruned" {
			return result, protocol.Fail("OUTPUT_NOT_RETAINED", "终端历史在读取期间已清理")
		}
		if page.NextAfter <= previous {
			return result, protocol.Fail("STORAGE_UNAVAILABLE", "终端历史分页未前进")
		}
	}
	screen := model.Snapshot()
	screen.AppliedThrough = page.Log.CommittedSeq
	v.Terminal.State = "closed"
	v.Terminal.InputLease = ""
	result.Terminal = v.Terminal
	result.Screen = &screen
	result.Log = &page.Log
	return result, nil
}

func (c *Core) terminalHistoryList(p protocol.ListParams, gui bool) (protocol.Page[protocol.TerminalView], error) {
	saved, err := c.db.TerminalSessions(p)
	result := protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{}, NextPageToken: saved.NextPageToken}
	if err != nil {
		return result, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, v := range saved.Items {
		view := v.Terminal
		if t := c.terminalState.terminals[view.ID]; t != nil {
			if !gui && (!c.allowed(t.view.HostID) || t.view.AIAccess == "locked" || t.view.AIReadPaused || t.view.AIHistoryProtected || !(t.view.ReadAllowed || isHumanControlMode(t.view) || (!t.view.AIAuthorized && c.hostState.hosts[t.view.HostID].Policy == "auto" && t.view.InputOwner == "ai"))) {
				continue
			}
			view = c.terminalView(t, gui)
		} else {
			if !gui && !c.archivedTerminalAllowed(view) {
				continue
			}
			view.State = "closed"
			view.InputLease = ""
		}
		if !gui {
			view.InputLease = ""
		}
		result.Items = append(result.Items, view)
	}
	return result, nil
}

// Forgetting a closed tab never sends a remote close or changes a live lease.
func (c *Core) TerminalForget(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.terminalState.terminals[id]
	if t == nil {
		return protocol.Fail("NOT_FOUND", "终端不存在")
	}
	if t.view.State != "closed" {
		return protocol.Fail("RESOURCE_BUSY", "只能移除已经关闭的终端标签")
	}
	c.terminalState.removeLocked(id)
	c.signalDomains(SnapshotDomains{Terminals: true})
	return nil
}
