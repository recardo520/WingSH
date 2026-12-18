package core

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func TestPendingAcrossSessions(t *testing.T) {
	c, w := secretBundleDevice(t)
	var hosts []string
	for _, policy := range []string{"auto", "deny", "auto"} {
		h, err := c.SaveHost(HostInput{Name: protocol.ID("name"), Address: "localhost", User: "tester", Policy: policy})
		if err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, h.ID)
	}
	if _, err := c.SaveWorkspace(WorkspaceInput{ID: w, Name: "project", HostIDs: hosts[:2]}); err != nil {
		t.Fatal(err)
	}
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	grantAccess(t, c, a, w, t.TempDir())
	if r := accessRPC(c, b, "pending.list", protocol.ListParams{}); r.OK {
		t.Fatal("inherited a grant")
	}
	grantAccess(t, c, b, w, t.TempDir())
	params := protocol.SecretParams{Environment: "prod", IdempotencyKey: "private-key", Items: []protocol.SecretItem{{Key: "PRIVATE_KEY", Type: "token", Purpose: "private-purpose"}}}
	req := accessRPC(c, a, "secrets.request", params)
	if !req.OK {
		t.Fatal(req.Error)
	}
	id := req.Data.(protocol.SecretStatus).RequestID
	for i, state := range []string{"pending_approval", "running", "unknown", "unknown", "succeeded", "running", "running"} {
		host := hosts[0]
		if i >= 5 {
			host = hosts[i-4]
		}
		j := protocol.Job{ID: "job_" + string(rune('a'+i)), HostID: host, State: state, ResolvedManually: i == 3, Name: "private-name", IdempotencyKey: protocol.ID("private-key"), CreatedAt: time.Now()}
		if _, _, err := c.db.InsertJobExecution(j, store.ExecutionRecord{Script: "private-script"}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	c.mu.Lock()
	c.terminalState.terminals = make(map[string]*liveTerminal)
	c.connectionState.connectRequests = make(map[string]*connectRequest)
	c.terminalState.terminalAttachRequests = make(map[string]*terminalAttachRequest)
	c.terminalState.terminals["term_a"] = &liveTerminal{view: protocol.TerminalView{ID: "term_a", HostID: hosts[0], State: "ready", InputOwner: "ai", InputLease: "private-lease"}, boundToken: "private-binding"}
	c.connectionState.connectRequests["creq_a"] = &connectRequest{workspace: w, token: "private-resume", lastPoll: now, view: protocol.ConnectRequestItem{HostID: hosts[0], State: "pending", RequestID: "creq_a", ExpiresAt: now.Add(time.Minute)}}
	c.terminalState.terminalAttachRequests["attach_a"] = &terminalAttachRequest{workspace: w, token: "private-resume", lastPoll: now, view: protocol.TerminalAttachRequestItem{HostID: hosts[0], State: "pending", RequestID: "attach_a", ExpiresAt: now.Add(time.Minute)}}
	c.mu.Unlock()
	t.Cleanup(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.terminalState.terminals, "term_a")
		delete(c.connectionState.connectRequests, "creq_a")
		delete(c.terminalState.terminalAttachRequests, "attach_a")
	})
	p := protocol.ListParams{Limit: 1, WorkspaceID: w}
	var ids []string
	for {
		r := accessRPC(c, b, "pending.list", p)
		if !r.OK {
			t.Fatal(r.Error)
		}
		page := r.Data.(protocol.Page[protocol.PendingItem])
		raw, err := json.Marshal(page)
		if err != nil || len(page.Items) != 1 || strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "PRIVATE_KEY") {
			t.Fatal("invalid projection", string(raw))
		}
		ids = append(ids, page.Items[0].ID)
		if page.NextPageToken == "" {
			break
		}
		if len(ids) > 8 || page.NextPageToken == p.PageToken {
			t.Fatal("cursor loop")
		}
		p.PageToken = page.NextPageToken
	}
	if !slices.Equal(ids, []string{"creq_a", "job_a", "job_b", "job_c", id, "term_a", "attach_a"}) {
		t.Fatal(ids)
	}
	if r := accessRPC(c, b, "pending.list", protocol.ListParams{WorkspaceID: "other"}); r.OK {
		t.Fatal("forged scope")
	}
	if err := c.DecideProjectSecrets(SecretDecision{ID: id, Action: "reject"}, nil); err != nil {
		t.Fatal(err)
	}
	q := protocol.SecretParams{Environment: "prod", RequestID: id}
	r := accessRPC(c, b, "secrets.list", q)
	if !r.OK || r.Data.(protocol.SecretStatus).State != "rejected" {
		t.Fatal("decision unavailable", r.Error)
	}
	r = accessRPC(c, b, "pending.list", protocol.ListParams{})
	if !r.OK || len(r.Data.(protocol.Page[protocol.PendingItem]).Items) != 6 {
		t.Fatal("decided request still pending", r.Error)
	}
}
