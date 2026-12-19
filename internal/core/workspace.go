package core

import (
	"errors"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"wingsh/internal/protocol"
	"wingsh/internal/workspacepath"
)

type WorkspaceInput struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	LocalPath string   `json:"local_path"`
	HostIDs   []string `json:"host_ids"`
}

func (c *Core) Workspaces(gui bool) ([]protocol.Workspace, error) {
	items, err := c.db.Workspaces()
	if err != nil {
		return nil, err
	}
	if !gui {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := range items {
			ids := []string{}
			for _, id := range items[i].HostIDs {
				if c.allowed(id) {
					ids = append(ids, id)
				}
			}
			items[i].HostIDs = ids
		}
	}
	return items, nil
}

func workspaceConstraint(err error) error {
	var constraint interface{ Code() int }
	if errors.As(err, &constraint) && constraint.Code()&255 == 19 {
		return protocol.Fail("INVALID_ARGUMENT", "工作区名称或目录重复，或关联的工作区/主机不存在")
	}
	return err
}

func (c *Core) SaveWorkspace(in WorkspaceInput) (protocol.Workspace, error) {
	unlockChanges := c.lockWorkspaceChanges()
	defer unlockChanges()
	hosts := slices.Clone(in.HostIDs)
	removed := map[string]bool{}
	if in.ID != "" {
		previous, err := c.db.Workspace(in.ID)
		if err != nil {
			return protocol.Workspace{}, err
		}
		hosts = append(hosts, previous.HostIDs...)
		for _, host := range previous.HostIDs {
			if !slices.Contains(in.HostIDs, host) {
				removed[host] = true
			}
		}
	}
	unlockHosts := c.lockWorkspaceHostGates(hosts)
	defer unlockHosts()
	w := protocol.Workspace{ID: in.ID, Name: strings.TrimSpace(in.Name), LocalPath: in.LocalPath, HostIDs: []string{}}
	if w.Name == "" || !utf8.ValidString(w.Name) || utf8.RuneCountInString(w.Name) > 100 || strings.ContainsAny(w.Name, "\x00\r\n") {
		return w, protocol.Fail("INVALID_ARGUMENT", "工作区名称必须为 1–100 个字符，且不能包含换行或 NUL")
	}
	if w.ID == "" {
		w.ID = protocol.ID("ws")
	} else if _, err := c.db.Workspace(w.ID); err != nil {
		return w, err
	}
	if w.LocalPath != "" {
		var err error
		w.LocalPath, err = workspacepath.Normalize(w.LocalPath)
		if err != nil {
			return w, protocol.Fail("INVALID_ARGUMENT", "工作区目录无效: "+err.Error())
		}
	}
	seen := map[string]bool{}
	c.mu.Lock()
	for _, id := range in.HostIDs {
		if _, ok := c.hostState.hosts[id]; !ok {
			c.mu.Unlock()
			return w, protocol.Fail("INVALID_ARGUMENT", "关联的主机不存在: "+id)
		}
		if !seen[id] {
			seen[id] = true
			w.HostIDs = append(w.HostIDs, id)
		}
	}
	c.mu.Unlock()
	for h := range removed {
		if err := c.secrets.allowRemoval(w.ID, h); err != nil {
			return w, err
		}
	}
	sort.Strings(w.HostIDs)
	if err := c.db.SaveWorkspace(w); err != nil {
		return w, workspaceConstraint(err)
	}
	c.mu.Lock()
	revokeErr := c.revokeWorkspaceResourcesLocked(w.ID, removed)
	c.signal()
	c.mu.Unlock()
	return w, revokeErr
}

func (c *Core) DeleteWorkspace(id string) error {
	unlockChanges := c.lockWorkspaceChanges()
	defer unlockChanges()
	unlockHosts, err := c.lockWorkspaceHosts(id)
	if err != nil {
		return err
	}
	defer unlockHosts()
	if err := c.secrets.allowRemoval(id, ""); err != nil {
		return err
	}
	if err := c.db.DeleteWorkspace(id); err != nil {
		return err
	}
	c.cancelKube(id, "")
	c.mu.Lock()
	revokeErr := c.revokeWorkspaceResourcesLocked(id, nil)
	c.signal()
	c.mu.Unlock()
	return revokeErr
}

// workspaceHostSet is a routing filter. Callers still enforce host policy.
func (c *Core) workspaceHostSet(id string) (map[string]bool, error) {
	if id == "" {
		return nil, nil
	}
	w, err := c.db.Workspace(id)
	if err != nil {
		return nil, err
	}
	ids := map[string]bool{}
	for _, host := range w.HostIDs {
		ids[host] = true
	}
	return ids, nil
}
