package core

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"
	"wingsh/internal/store"

	"wingsh/internal/protocol"
)

func TestWorkspaceManagementAndFilteredDiscovery(t *testing.T) {
	c := securityCore(t)
	allowed, err := c.SaveHost(HostInput{Name: "visible", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	denied, err := c.SaveHost(HostInput{Name: "hidden", Address: "localhost", User: "tester", Policy: "deny"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	w, err := c.SaveWorkspace(WorkspaceInput{Name: " 项目甲 ", LocalPath: filepath.Join(dir, "."), HostIDs: []string{denied.ID, allowed.ID, allowed.ID}})
	if err != nil || w.Name != "项目甲" || len(w.HostIDs) != 2 {
		t.Fatalf("%+v %v", w, err)
	}
	if _, err = c.SaveWorkspace(WorkspaceInput{Name: "重复路径", LocalPath: dir}); err == nil {
		t.Fatal("duplicate path accepted")
	}
	if _, err = c.SaveWorkspace(WorkspaceInput{Name: "项目甲"}); err == nil {
		t.Fatal("duplicate name accepted")
	}
	r := projectRPC(c, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "workspace-read", Method: "workspaces.list", Params: []byte(`{"workspace_id":"` + w.ID + `"}`)})
	if !r.OK {
		t.Fatal(r.Error)
	}
	page := r.Data.(protocol.Page[protocol.Workspace])
	if len(page.Items) != 1 || len(page.Items[0].HostIDs) != 1 || page.Items[0].HostIDs[0] != allowed.ID {
		t.Fatalf("deny host disclosed: %+v", page)
	}
	for _, method := range []string{"workspaces.save", "workspaces.delete", "SaveWorkspace", "DeleteWorkspace"} {
		r = projectRPC(c, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "workspace-write", Method: method, Params: []byte(`{"workspace_id":"` + w.ID + `"}`)})
		if r.OK {
			t.Fatalf("AI administration exposed: %s", method)
		}
	}
	ids := []string{w.ID}
	in := HostInput{ID: allowed.ID, Name: allowed.Name, Address: allowed.Address, User: allowed.User, Policy: "auto", WorkspaceIDs: &ids}
	if _, err = c.SaveHost(in); err != nil {
		t.Fatal(err)
	}
	in.WorkspaceIDs = nil
	if _, err = c.SaveHost(in); err != nil {
		t.Fatal(err)
	}
	items, _ := c.Workspaces(true)
	if len(items[0].HostIDs) != 2 {
		t.Fatal("nil host input lost membership")
	}
	empty := []string{}
	in.WorkspaceIDs = &empty
	if _, err = c.SaveHost(in); err != nil {
		t.Fatal(err)
	}
	items, _ = c.Workspaces(true)
	if len(items[0].HostIDs) != 1 || items[0].HostIDs[0] != denied.ID {
		t.Fatal("empty host input did not clear only requested host")
	}
}

func TestWorkspaceJobsFilterBeforePagination(t *testing.T) {
	c := securityCore(t)
	var hosts []protocol.Host
	for _, policy := range []string{"auto", "auto", "deny"} {
		h, err := c.SaveHost(HostInput{Name: protocol.ID("name"), Address: "localhost", User: "tester", Policy: policy})
		if err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, h)
	}
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "A", HostIDs: []string{hosts[0].ID, hosts[2].ID}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		j := protocol.Job{ID: fmt.Sprintf("job_%02d", i), HostID: hosts[i%3].ID, IdempotencyKey: fmt.Sprint(i), State: "succeeded", CreatedAt: time.Now().Add(time.Duration(i) * time.Second)}
		if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
	}
	p := protocol.ListParams{WorkspaceID: w.ID, Limit: 2}
	seen := map[string]bool{}
	for {
		data, _ := json.Marshal(p)
		r := projectRPC(c, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "jobs", Method: "jobs.list", Params: data})
		if !r.OK {
			t.Fatal(r.Error)
		}
		page := r.Data.(protocol.Page[protocol.Job])
		for _, j := range page.Items {
			if j.HostID != hosts[0].ID || seen[j.ID] {
				t.Fatal("wrong scope or duplicate page", j)
			}
			seen[j.ID] = true
		}
		if page.NextPageToken == "" {
			break
		}
		p.PageToken = page.NextPageToken
	}
	if len(seen) != 4 {
		t.Fatalf("pagination lost jobs: %d", len(seen))
	}
	p.HostID = hosts[1].ID
	p.PageToken = ""
	data, _ := json.Marshal(p)
	r := projectRPC(c, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "intersection", Method: "jobs.list", Params: data})
	if r.OK || r.Error.Code != "WORKSPACE_ACCESS_DENIED" {
		t.Fatal("host intersection not empty", r.Error)
	}
	if err = c.DeleteWorkspace(w.ID); err != nil {
		t.Fatal(err)
	}
	data, _ = json.Marshal(protocol.ListParams{WorkspaceID: w.ID})
	r = projectRPC(c, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "deleted", Method: "jobs.list", Params: data})
	if r.OK || r.Error.Code != "NOT_FOUND" {
		t.Fatal("deleted workspace expanded to global", r.Error)
	}
}

func TestPendingApprovalsIndependentOfHistoryAndMemoryOverlay(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "test", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 205; i++ {
		state := "succeeded"
		if i < 3 {
			state = "pending_approval"
		}
		j := protocol.Job{ID: fmt.Sprintf("job_%03d", i), HostID: h.ID, IdempotencyKey: fmt.Sprint(i), State: state, CreatedAt: base.Add(time.Duration(i) * time.Second)}
		if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	c.jobState.tasks["job_000"] = &task{job: protocol.Job{ID: "job_000", HostID: h.ID, State: "succeeded"}}
	c.jobState.tasks["job_001"] = &task{job: protocol.Job{ID: "job_001", HostID: h.ID, State: "pending_approval", CreatedAt: base}}
	c.jobState.tasks["job_memory"] = &task{job: protocol.Job{ID: "job_memory", HostID: h.ID, State: "pending_approval", CreatedAt: base}}
	c.mu.Unlock()
	s, err := c.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Jobs) != 200 || len(s.PendingApprovals) != 3 {
		t.Fatalf("history=%d pending=%+v", len(s.Jobs), s.PendingApprovals)
	}
	seen := map[string]bool{}
	for _, j := range s.PendingApprovals {
		seen[j.ID] = true
	}
	if seen["job_000"] || !seen["job_001"] || !seen["job_002"] || !seen["job_memory"] {
		t.Fatal("pending overlay incorrect", seen)
	}
	// Synthetic in-memory tasks have no engine lifecycle; remove before shutdown.
	c.mu.Lock()
	delete(c.jobState.tasks, "job_000")
	delete(c.jobState.tasks, "job_001")
	delete(c.jobState.tasks, "job_memory")
	c.mu.Unlock()
}
