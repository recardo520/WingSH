package core

import (
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

// Kubernetes continuation data is untrusted. Keep it off the wire and out
// of approvals and audits. A handle is only a position, never a read grant.
type kubePage struct {
	query                protocol.KubeQuery
	auth                 *store.WorkspaceSession
	caller, continuation string
	expires              time.Time
}

func (c *Core) kubeContinuation(op *kubeOperation) (string, error) {
	q := op.review.Query
	if q.PageToken == "" {
		return "", nil
	}
	c.mu.Lock()
	page, ok := c.kubePages[q.PageToken]
	c.mu.Unlock()
	q.PageToken = ""
	if !ok || page.query != q || !sameWorkspaceAuthorization(page.auth, op.auth) || page.caller != op.review.Caller || !time.Now().Before(page.expires) {
		return "", protocol.Fail("KUBE_PAGE_EXPIRED", "Invalid or expired page token; restart from the first page")
	}
	return page.continuation, nil
}

func (c *Core) rememberKubePage(op *kubeOperation, next string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.kubePages == nil {
		c.kubePages = make(map[string]kubePage)
	}
	now := time.Now()
	oldest := ""
	for id, page := range c.kubePages {
		if !now.Before(page.expires) {
			delete(c.kubePages, id)
			continue
		}
		if oldest == "" || page.expires.Before(c.kubePages[oldest].expires) {
			oldest = id
		}
	}
	if len(c.kubePages) >= 256 {
		delete(c.kubePages, oldest)
	}
	id := protocol.ID("page")
	q := op.review.Query
	q.PageToken = ""
	c.kubePages[id] = kubePage{query: q, auth: op.auth, caller: op.review.Caller, continuation: next, expires: now.Add(5 * time.Minute)}
	return id
}
