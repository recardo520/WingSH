package store

import (
	"bytes"

	"reflect"
	"testing"

	"wingsh/internal/protocol"
)

func TestWorkspaceRelationshipsAreAtomic(t *testing.T) {
	s := testStore(t)
	h := protocol.Host{ID: "host_a", Name: "original"}
	if err := s.SaveHost(h); err != nil {
		t.Fatal(err)
	}
	w := protocol.Workspace{ID: "ws_a", Name: "A", LocalPath: "/project", HostIDs: []string{h.ID, h.ID}}
	if err := s.SaveWorkspace(w); err != nil {
		t.Fatal(err)
	}
	got, err := s.Workspace(w.ID)
	if err != nil || !reflect.DeepEqual(got.HostIDs, []string{h.ID}) {
		t.Fatalf("%+v %v", got, err)
	}
	var body []byte
	if err = s.read.QueryRow("SELECT body FROM workspaces WHERE id=?", w.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte("host_ids")) {
		t.Fatal("duplicated membership in body")
	}
	for _, other := range []protocol.Workspace{
		{ID: "ws_duplicate_name", Name: "A"},
		{ID: "ws_duplicate_path", Name: "B", LocalPath: "/project"},
	} {
		if err = s.SaveWorkspace(other); err == nil {
			t.Fatal("duplicate identity accepted")
		}
	}
	for _, id := range []string{"ws_empty_1", "ws_empty_2"} {
		if err = s.SaveWorkspace(protocol.Workspace{ID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	w.Name = "must roll back"
	w.HostIDs = []string{"host_missing"}
	if err = s.SaveWorkspace(w); err == nil {
		t.Fatal("unknown host accepted")
	}
	got, _ = s.Workspace(w.ID)
	if got.Name != "A" || !reflect.DeepEqual(got.HostIDs, []string{h.ID}) {
		t.Fatalf("partial workspace save: %+v", got)
	}
	bad := []string{"ws_missing"}
	h.Name = "must roll back"
	if err = s.SaveHostWithWorkspaces(h, &bad); err == nil {
		t.Fatal("unknown workspace accepted")
	}
	prior, _ := s.Host(h.ID)
	if prior.Name != "original" {
		t.Fatal("partial host save")
	}
	got, _ = s.Workspace(w.ID)
	if len(got.HostIDs) != 1 {
		t.Fatal("old membership lost on failure")
	}
	h.Name = "updated"
	if err = s.SaveHost(h); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Workspace(w.ID)
	if len(got.HostIDs) != 1 {
		t.Fatal("nil membership replaced associations")
	}
	empty := []string{}
	if err = s.SaveHostWithWorkspaces(h, &empty); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Workspace(w.ID)
	if len(got.HostIDs) != 0 {
		t.Fatal("explicit empty did not clear associations")
	}
	ids := []string{w.ID, "ws_empty_1", w.ID}
	if err = s.SaveHostWithWorkspaces(h, &ids); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteWorkspace(w.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Host(h.ID); err != nil {
		t.Fatal("workspace deletion removed host")
	}
	other, _ := s.Workspace("ws_empty_1")
	if len(other.HostIDs) != 1 {
		t.Fatal("workspace deletion changed another workspace")
	}
	if _, err = s.db.Exec("DELETE FROM hosts WHERE id=?", h.ID); err != nil {
		t.Fatal(err)
	}
	other, _ = s.Workspace("ws_empty_1")
	if len(other.HostIDs) != 0 {
		t.Fatal("host relationship cascade missing")
	}
}
