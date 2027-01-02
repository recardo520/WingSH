package core

import (
	"context"
	"encoding/base64"
	"sort"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

func pendingKey(item protocol.PendingItem) string { return item.Kind + ":" + item.ID }

// A cursor is only a sort position. Each page resolves the session again and
// the normal read gate rechecks the grant and host policies before publication.
func (c *Core) pendingPage(ctx context.Context, w protocol.Workspace, p protocol.ListParams) (protocol.Page[protocol.PendingItem], error) {
	var empty protocol.Page[protocol.PendingItem]
	if p.Limit == 0 {
		p.Limit = 50
	}
	if p.Limit < 1 || p.Limit > 200 {
		return empty, protocol.Fail("INVALID_ARGUMENT", "limit 必须在 1–200 之间")
	}
	raw, err := base64.RawURLEncoding.DecodeString(p.PageToken)
	if err != nil {
		return empty, protocol.Fail("INVALID_ARGUMENT", "分页游标无效")
	}
	cursor := string(raw)
	allowed := make(map[string]bool)
	trust := make(map[string]string)
	var hosts []string
	items, err := c.db.PendingScales(w.ID)
	if err != nil {
		return empty, err
	}
	mutations, err := c.db.PendingKubeMutations(w.ID)
	if err != nil {
		return empty, err
	}
	items = append(items, mutations...)
	c.mu.Lock()
	for _, host := range w.HostIDs {
		if c.allowed(host) {
			allowed[host] = true
			hosts = append(hosts, host)
			if digest, err := c.secretTrustLocked(host); err == nil {
				trust[host] = digest
			}
		}
	}
	now := time.Now()
	for _, op := range c.kubeOps {
		if op.ctx.Err() != nil || !op.ai || op.review.Query.WorkspaceID != w.ID || !sameWorkspaceAuthorization(op.auth, workspaceAuthorization(ctx)) {
			continue
		}
		if op.stream != nil && !op.stream.taken.Load() {
			items = append(items, protocol.PendingItem{Kind: "kube_stream", ID: op.review.ID, State: op.review.Query.Resource})
		}
		if op.waiting && now.Before(op.deadline) {
			items = append(items, protocol.PendingItem{Kind: "kube_review", ID: op.review.ID, State: "pending"})
		}
	}
	items = c.appendPendingConnectionsLocked(items, w.ID, allowed, now)
	items = c.appendPendingTerminalsLocked(items, w.ID, allowed, now)
	for _, conn := range c.connectionState.connections {
		if allowed[conn.view.HostID] && conn.view.State == "awaiting_user_action" {
			items = append(items, protocol.PendingItem{Kind: "connection", ID: conn.view.ID, HostID: conn.view.HostID, State: conn.view.State})
		}
	}
	c.mu.Unlock()

	// Match jobs.list host visibility without fetching logs or full job bodies.
	if cursor < "job:" || strings.HasPrefix(cursor, "job:") {
		after := ""
		if strings.HasPrefix(cursor, "job:") {
			after = strings.TrimPrefix(cursor, "job:")
		}
		// Job status prefers live tasks while a transition is being persisted.
		// Refill the page when a terminal task displaced another pending row.
		for remaining := p.Limit + 1; remaining > 0; {
			jobs, err := c.db.PendingJobsForHosts(ctx, hosts, after, remaining)
			if err != nil {
				return empty, err
			}
			exhausted := len(jobs) < remaining
			c.mu.Lock()
			for _, j := range jobs {
				after = j.ID
				if t := c.jobState.tasks[j.ID]; t != nil {
					if !t.job.Unresolved() || t.job.HostID != j.HostID {
						continue
					}
					j.State = t.job.State
				}
				items = append(items, j)
				remaining--
			}
			c.mu.Unlock()
			if exhausted {
				break
			}
		}
	}
	c.secrets.mu.Lock()
	if c.secrets.locked() {
		c.secrets.mu.Unlock()
		return empty, secretLocked()
	}
	for _, r := range c.secrets.catalog.Requests {
		if r.Workspace != w.ID || r.Decision != "" {
			continue
		}
		if r.Host != "" && (trust[r.Host] == "" || trust[r.Host] != r.Trust) {
			continue
		}
		items = append(items, protocol.PendingItem{Kind: "secret_request", ID: r.ID, HostID: r.Host, Environment: r.Environment, State: "pending"})
	}
	c.secrets.mu.Unlock()
	sort.Slice(items, func(i, j int) bool { return pendingKey(items[i]) < pendingKey(items[j]) })
	return paginate(items, p, pendingKey)
}
