package core

import (
	"sort"

	"wingsh/internal/protocol"
	"wingsh/internal/risk"
	"wingsh/internal/store"
)

type Snapshot struct {
	KubeBindings             []protocol.KubeBinding               `json:"kube_bindings,omitempty"`
	PendingKube              []protocol.KubeReview                `json:"pending_kube,omitempty"`
	ProjectSecrets           SecretOverview                       `json:"project_secrets"`
	PendingWorkspaceRequests []protocol.WorkspaceAccessRequest    `json:"pending_workspace_requests,omitempty"`
	PendingConnectRequests   []protocol.ConnectRequestItem        `json:"pending_connect_requests,omitempty"`
	PendingTerminalRequests  []protocol.TerminalAttachRequestItem `json:"pending_terminal_requests,omitempty"`
	ConnectionTests          []protocol.TestConnectionResult      `json:"connection_tests,omitempty"`
	Privacy                  PrivacySummary                       `json:"privacy"`
	DeletedHosts             []store.DeletedHost                  `json:"deleted_hosts"`
	ApprovalGrants           []ApprovalGrant                      `json:"approval_grants"`
	Workspaces               []protocol.Workspace                 `json:"workspaces"`
	PendingApprovals         []protocol.Job                       `json:"pending_approvals"`
	Authentication           []AuthChallenge                      `json:"authentication"`
	Hosts                    []protocol.Host                      `json:"hosts"`
	Connections              []protocol.Connection                `json:"connections"`
	Jobs                     []protocol.Job                       `json:"jobs"`
	Trust                    []TrustView                          `json:"trust"`
	SleepHeld                bool                                 `json:"sleep_held"`
	SleepError               string                               `json:"sleep_error,omitempty"`
	PruneError               string                               `json:"prune_error,omitempty"`
	StorageError             string                               `json:"storage_error,omitempty"`
}

type Details struct {
	SecretReview      *SecretReview          `json:"secret_review,omitempty"`
	FileBackupMissing bool                   `json:"file_backup_missing,omitempty"`
	FileBefore        string                 `json:"file_before,omitempty"`
	FileAfter         string                 `json:"file_after,omitempty"`
	Risks             []protocol.RiskFinding `json:"risks"`
	Job               protocol.Job           `json:"job"`
	Script            string                 `json:"script"`
	Execution         protocol.Execution     `json:"execution"`
	Delivered         uint64                 `json:"delivered_through_seq"`
	RestoredAliases   int                    `json:"restored_aliases,omitempty"`
	SourceHostIDs     []string               `json:"source_host_ids,omitempty"`
}

func (c *Core) Snapshot() (Snapshot, error) {
	return c.SnapshotDomains(SnapshotDomains{Hosts: true, Connections: true, Jobs: true, Workspaces: true, Terminals: true, Privacy: true})
}

func (c *Core) SnapshotDomains(d SnapshotDomains) (Snapshot, error) {
	var s Snapshot
	if d.Workspaces {
		s.PendingWorkspaceRequests = c.pendingWorkspaceRequests()
		s.ProjectSecrets = c.secretOverview()
	}
	if d.Privacy || d.Hosts {
		c.privacyState.privacyMu.RLock()
	}
	c.mu.Lock()
	s.SleepHeld, s.SleepError, s.PruneError, s.StorageError = c.sleepState.sleepHeld, c.sleepState.sleepError, c.pruneError, c.storageError
	if d.Privacy {
		s.Privacy = c.privacySummary()
	}
	if d.Hosts {
		s.Hosts = []protocol.Host{}
		for _, h := range c.hostState.hosts {
			h = c.credentialViewLocked(h)
			h.PrivacyEnabled = c.privacyEffective(h.ID)
			h.PrivacyMode = "off"
			if h.PrivacyEnabled {
				h.PrivacyMode = c.privacyState.privacy.Mode
			}
			s.Hosts = append(s.Hosts, h)
		}
		s.ApprovalGrants = []ApprovalGrant{}
		for _, grant := range c.hostState.approvalGrants {
			if c.grantHostValid(grant.HostID, grant) {
				s.ApprovalGrants = append(s.ApprovalGrants, grant)
			}
		}
		sort.Slice(s.Hosts, func(i, j int) bool { return s.Hosts[i].Name < s.Hosts[j].Name })
	}
	if d.Privacy || d.Hosts {
		c.privacyState.privacyMu.RUnlock()
	}
	if d.Workspaces {
		for _, op := range c.kubeOps {
			if op.waiting {
				s.PendingKube = append(s.PendingKube, op.review)
			}
		}
		sort.Slice(s.PendingKube, func(i, j int) bool { return s.PendingKube[i].ExpiresAt < s.PendingKube[j].ExpiresAt })
	}
	if d.Terminals {
		s.PendingTerminalRequests = c.pendingTerminalRequestsLocked()
	}
	if d.Connections {
		s.Connections = []protocol.Connection{}
		s.Trust = []TrustView{}
		s.PendingConnectRequests = c.pendingConnectRequestsLocked()
		for _, test := range c.connectionState.connectionTests {
			s.ConnectionTests = append(s.ConnectionTests, c.testResultLocked(test))
		}
		for _, lc := range c.connectionState.connections {
			if lc.challenge != nil {
				s.Authentication = append(s.Authentication, lc.challenge.view)
			}
			s.Connections = append(s.Connections, lc.view)
			if lc.trust != nil && lc.view.State == "awaiting_user_action" {
				s.Trust = append(s.Trust, TrustView{lc.view.ID, func() string {
					if lc.trust.HostID != "" {
						return lc.trust.HostID
					}
					return lc.view.HostID
				}(), lc.trust.Fingerprint, lc.trust.Changed, lc.trust.TypeChanged})
			}
		}
	}
	c.mu.Unlock()
	rows, e := c.db.ReadSnapshotDomains(c.ctx, store.SnapshotDomains{Hosts: d.Hosts, Jobs: d.Jobs, Workspaces: d.Workspaces})
	if e != nil {
		return s, e
	}
	s.KubeBindings = rows.KubeBindings
	s.DeletedHosts, s.Workspaces = rows.DeletedHosts, rows.Workspaces
	if !d.Jobs {
		return s, nil
	}
	s.Jobs = rows.Jobs
	c.mu.Lock()
	defer c.mu.Unlock()
	// Persisted pending rows may lag in-memory transitions, while new tasks may
	// not yet be visible in the read snapshot. Overlay both by job ID.
	byID := map[string]protocol.Job{}
	for _, j := range rows.PendingApprovals {
		byID[j.ID] = j
	}
	for id, t := range c.jobState.tasks {
		j := c.taskView(t)
		if j.State == "pending_approval" {
			byID[id] = j
		} else {
			delete(byID, id)
		}
	}
	s.PendingApprovals = []protocol.Job{}
	for _, j := range byID {
		s.PendingApprovals = append(s.PendingApprovals, j)
	}
	sort.Slice(s.PendingApprovals, func(i, j int) bool {
		a, b := s.PendingApprovals[i], s.PendingApprovals[j]
		if a.CreatedAt.Equal(b.CreatedAt) {
			return a.ID < b.ID
		}
		return a.CreatedAt.Before(b.CreatedAt)
	})
	for i, j := range s.Jobs {
		if t := c.jobState.tasks[j.ID]; t != nil {
			s.Jobs[i] = c.taskView(t)
		}
	}
	return s, nil
}

func (c *Core) Details(id string) (Details, error) {
	c.mu.Lock()
	j, err := c.job(id)
	if err != nil {
		c.mu.Unlock()
		return Details{}, err
	}
	detail := Details{Job: j, Execution: protocol.Execution{Cwd: j.Cwd, Interpreter: j.Interpreter, RunTimeoutMS: j.RunTimeoutMS}}
	inMemory := c.jobState.tasks[id] != nil
	if t := c.jobState.tasks[id]; t != nil {
		detail.Job = c.taskView(t)
		detail.Script = t.script
		detail.Execution = t.execution
		if u := t.secretUse; u != nil && u.Command != "" {
			detail.SecretReview = &SecretReview{Missing: u.missing(), NewScope: u.newScope(), Workspace: u.Workspace, Environment: u.Environment, Fields: []string{t.execution.SudoSecret}}
			if t.execution.CredentialUse != nil {
				detail.SecretReview.Fields = []string{t.execution.CredentialUse.Key}
				detail.SecretReview.Path = t.execution.CredentialUse.URL
			}
		}
		detail.Execution.Env = append([]string(nil), t.execution.Env...)
		detail.RestoredAliases = t.restoredAliases
		detail.SourceHostIDs = append([]string(nil), t.sourceHostIDs...)
		t.outputMu.Lock()
		detail.Delivered = t.delivered
		t.outputMu.Unlock()
	}
	c.mu.Unlock()
	record, err := c.db.ExecutionRecord(id)
	if err != nil {
		if e := asError(err); e.Code == "NOT_FOUND" || store.IsNotFound(err) {
			return detail, nil
		}
		return Details{}, err
	}
	detail.Script = record.Script
	if !inMemory && record.Execution.SchemaVersion != 0 {
		detail.Execution = record.Execution
		detail.RestoredAliases = record.RestoredAliases
		detail.SourceHostIDs = record.SourceHostIDs
	}
	if detail.Execution.FileApply != nil && detail.Execution.FileApply.UploadID == "" {
		r, e := c.db.FileRecord(detail.Execution.FileApply.ChangeID)
		if e != nil {
			if !store.IsNotFound(e) {
				return detail, e
			}
			detail.FileBackupMissing = true
		} else if r.Spec.ProjectSecret {
			review, err := c.secretReview(r)
			if err != nil {
				return detail, err
			}
			detail.SecretReview = &review
			detail.Script = ""
		} else if c.secrets.protected(r.HostID, r.Spec.Path) {
			detail.FileBackupMissing = true
		} else if !r.Spec.Binary {
			filter := c.secrets.filter(r.HostID)
			detail.FileBefore = filter.Mask(string(r.Before))
			detail.FileAfter = filter.Mask(string(r.Candidate))
		}
	}
	if detail.Execution.Inspection == nil && detail.Execution.FileApply == nil {
		detail.Risks = risk.Analyze(detail.Script, detail.Execution.Interpreter)
	}
	return detail, nil
}
