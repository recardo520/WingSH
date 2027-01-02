package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"wingsh/internal/kube"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

type kubeRecord struct {
	Binding protocol.KubeBinding
	Config  kube.Snapshot
}

type kubeOperation struct {
	ai       bool
	auth     *store.WorkspaceSession
	stream   *clusterStream
	ctx      context.Context
	deadline time.Time
	review   protocol.KubeReview
	cancel   context.CancelFunc
	decision chan bool
	waiting  bool
}

func (c *Core) PreviewKube(src protocol.KubeSource) (protocol.KubePreview, error) {
	preview, _, err := kube.Read(src)
	return preview, err
}

func validKubePolicy(v string) bool { return v == "deny" || v == "confirm" || v == "auto" }

func (c *Core) ImportKube(src protocol.KubeSource, digest string, b protocol.KubeBinding) (protocol.KubeBinding, error) {
	var empty protocol.KubeBinding
	if len(b.Resources) > 64 {
		return empty, protocol.Fail("INVALID_ARGUMENT", "Too many resource scopes")
	}
	for _, resource := range b.Resources {
		name, group, _ := strings.Cut(resource, ".")
		if !kube.Label(name) || group != "" && !kube.ValidResourceName(group) {
			return empty, protocol.Fail("INVALID_ARGUMENT", "Expected explicit resource names and API groups")
		}
	}
	slices.Sort(b.Resources)
	b.Resources = slices.Compact(b.Resources)
	if (src.Context != "" && src.Context != b.Context) || b.ID != "" || b.WorkspaceID == "" || len(b.Namespaces) < 1 || len(b.Namespaces) > 64 || !validKubePolicy(b.ReadPolicy) || !validKubePolicy(b.LogPolicy) || !validKubePolicy(b.ScalePolicy) || !validKubePolicy(b.TerminalPolicy) || !validKubePolicy(b.MutationPolicy) {
		return empty, protocol.Fail("INVALID_ARGUMENT", "Invalid Kubernetes binding")
	}
	for _, ns := range b.Namespaces {
		if !kube.Label(ns) {
			return empty, protocol.Fail("INVALID_ARGUMENT", "Invalid namespace")
		}
	}
	slices.Sort(b.Namespaces)
	b.Namespaces = slices.Compact(b.Namespaces)
	preview, configs, err := kube.Read(src)
	if err != nil {
		return empty, err
	}
	snap, ok := configs[b.Context]
	if !ok || digest != preview.Digest {
		return empty, protocol.Fail("CONFIG_CONFLICT", "Unsupported or changed context; review Kubeconfig again")
	}
	b.ID = protocol.ID("kube")
	data, err := json.Marshal(kubeRecord{Binding: b, Config: snap})
	if err != nil {
		return empty, err
	}
	defer clear(data)
	unlock := c.lockWorkspaceChanges()
	defer unlock()
	if _, err = c.db.Workspace(b.WorkspaceID); err != nil {
		return empty, err
	}
	if err = c.db.SaveKubeBinding(b, data); err != nil {
		return empty, err
	}
	c.workspaceAccessChanged()
	return b, nil
}

func (c *Core) KubeBindings(workspace string) ([]protocol.KubeBinding, error) {
	return c.db.KubeBindings(workspace)
}

func (c *Core) RemoveKube(workspace, id string) error {
	unlock := c.lockWorkspaceChanges()
	defer unlock()
	if err := c.db.DeleteKubeBinding(workspace, id); err != nil {
		return err
	}
	c.cancelKube(workspace, id)
	c.workspaceAccessChanged()
	return nil
}

func (c *Core) cancelKube(workspace, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, page := range c.kubePages {
		if page.query.WorkspaceID == workspace && (id == "" || page.query.ClusterID == id) {
			delete(c.kubePages, key)
		}
	}
	for _, op := range c.kubeOps {
		if op.review.Query.WorkspaceID == workspace && (id == "" || op.review.Query.ClusterID == id) {
			op.cancel()
		}
	}
}

func (c *Core) kubeTarget(q protocol.KubeQuery, ai bool) (protocol.KubeBinding, string, error) {
	var zero protocol.KubeBinding
	denied := protocol.Fail("PERMISSION_DENIED", "Cluster, namespace or operation is not authorized")
	target := q
	if q.Version == "" && (q.Resource == "terminal" || q.Resource == "follow") {
		target.Resource = "logs"
	}
	if q.Version == "" && q.Resource == "scale" {
		target.Resource = "deployments"
	}
	if err := kube.Validate(target); err != nil {
		return zero, "", err
	}
	bindings, err := c.db.KubeBindings(q.WorkspaceID)
	if err != nil {
		return zero, "", err
	}
	for _, b := range bindings {
		if b.ID != q.ClusterID || !slices.Contains(b.Namespaces, q.Namespace) {
			continue
		}
		policy := b.ReadPolicy
		if q.Version != "" && !slices.Contains(b.Resources, kube.ResourceKey(q)) {
			return zero, "", denied
		}
		if q.Operation != "" {
			if !slices.Contains([]string{"create", "update", "patch", "delete"}, q.Operation) || q.Version == "" {
				return zero, "", denied
			}
			policy = b.MutationPolicy
		}
		if q.Version == "" && (q.Resource == "logs" || q.Resource == "follow") {
			policy = b.LogPolicy
		}
		if q.Version == "" && (q.Resource == "terminal" || q.Resource == "scale") {
			policy = b.ScalePolicy
			if q.Resource == "terminal" {
				policy = b.TerminalPolicy
			}
		}
		if ai && (!validKubePolicy(policy) || policy == "deny") {
			return zero, "", denied
		}
		return b, policy, nil
	}
	return zero, "", denied
}

func (c *Core) RespondKube(id string, allow bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	op := c.kubeOps[id]
	if op == nil || op.ctx.Err() != nil || !op.waiting || !time.Now().Before(op.deadline) {
		return protocol.Fail("NOT_FOUND", "Review expired")
	}
	op.waiting = false
	op.decision <- allow
	c.signalDomains(SnapshotDomains{Workspaces: true})
	return nil
}

func (c *Core) ReadKube(q protocol.KubeQuery) (protocol.KubeResult, error) {
	return c.readKube(c.ctx, q, "desktop", false)
}

func (c *Core) readKube(ctx context.Context, q protocol.KubeQuery, caller string, ai bool) (protocol.KubeResult, error) {
	var zero protocol.KubeResult
	if q.Operation != "" || q.Control {
		return zero, protocol.Fail("INVALID_ARGUMENT", "Read accepts no mutation or control request")
	}
	if err := kube.Validate(q); err != nil {
		return zero, err
	}
	b, policy, err := c.kubeTarget(q, ai)
	if err != nil {
		return zero, err
	}
	op, err := c.beginKube(ctx, b, q, caller, ai, 85*time.Second)
	if err != nil {
		return zero, err
	}
	defer c.endKube(op)
	ctx = op.ctx
	snap, err := c.kubeConfig(op, b)
	if err != nil {
		return zero, err
	}
	continuation, err := c.kubeContinuation(op)
	if err != nil {
		return zero, err
	}
	if err = c.approveKube(op, op.review, ai && policy == "confirm"); err != nil {
		return zero, err
	}
	result, next, err := kube.ReadAPI(ctx, snap, q, continuation)
	if err != nil {
		return zero, err
	}
	if ai || b.ScalePolicy == "deny" {
		for i := range result.Items {
			result.Items[i].Revision = ""
		}
	}
	if err = c.filterKube(ctx, b, snap, &result); err != nil {
		return zero, err
	}
	if _, _, err = c.kubeTarget(q, ai); err != nil {
		return zero, err
	}
	if err = c.checkWorkspaceGrant(workspaceAuthorization(ctx)); err != nil {
		return zero, err
	}
	if ctx.Err() != nil {
		return zero, protocol.Fail("CANCELLED", "Cluster read cancelled")
	}
	if err = c.kubeAudit(op.review, "read_completed"); err != nil {
		return zero, err
	}
	if next != "" {
		result.NextPageToken = c.rememberKubePage(op, next)
	}
	return result, nil
}

func sameKubeBinding(a, b protocol.KubeBinding) bool {
	return a.ID == b.ID && a.WorkspaceID == b.WorkspaceID && a.Context == b.Context && a.ReadPolicy == b.ReadPolicy && a.LogPolicy == b.LogPolicy && a.ScalePolicy == b.ScalePolicy && a.TerminalPolicy == b.TerminalPolicy && a.MutationPolicy == b.MutationPolicy && slices.Equal(a.Resources, b.Resources) && slices.Equal(a.Namespaces, b.Namespaces)
}

func (c *Core) filterKube(ctx context.Context, b protocol.KubeBinding, s kube.Snapshot, r *protocol.KubeResult) error {
	guard := c.secrets.guard.Load()
	if guard != nil && guard.locked {
		return secretLocked()
	}
	own := clusterSecrets(s)
	mask := func(v string) string {
		v = own.Mask(redact.StripANSI(v))
		if guard != nil {
			v = guard.projects[b.WorkspaceID].Mask(v)
		}
		return v
	}
	for i := range r.Items {
		item := &r.Items[i]
		item.Name = mask(item.Name)
		for j, name := range item.Containers {
			item.Containers[j] = mask(name)
		}
	}
	if r.Text == "" {
		return nil
	}
	engine, epoch := c.clusterEngine(b)
	text, err := engine.Filter(ctx, mask(r.Text))
	if err != nil {
		return protocol.Fail("REDACTION_FAILED", "Cluster output withheld")
	}
	c.privacyState.privacyMu.RLock()
	changed := epoch != c.privacyState.privacyEpoch
	c.privacyState.privacyMu.RUnlock()
	if changed || guard != c.secrets.guard.Load() {
		return protocol.Fail("REDACTION_CONFIG_CHANGED", "Protection settings changed; read again")
	}
	r.Text = text
	return nil
}

func clusterSecrets(s kube.Snapshot) *redact.SecretFilter {
	values := redact.SecretLiterals(s.Key)
	if len(s.Key) > 0 {
		values = append(values, base64.StdEncoding.EncodeToString(s.Key))
	}
	if s.Token != "" {
		values = append(values, s.Token)
	}
	return redact.NewSecretFilter(values)
}

func (c *Core) beginKube(parent context.Context, b protocol.KubeBinding, q protocol.KubeQuery, caller string, ai bool, d time.Duration) (*kubeOperation, error) {
	auth := cloneWorkspaceAuthorization(workspaceAuthorization(parent))
	if ai && (auth == nil || auth.WorkspaceID != b.WorkspaceID) {
		return nil, protocol.Fail("PERMISSION_DENIED", "Missing project grant")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || len(c.kubeOps) >= 16 || c.storageError != "" {
		return nil, protocol.Fail("RESOURCE_BUSY", "Desktop unavailable or too many Kubernetes operations")
	}
	if c.kubeOps == nil {
		c.kubeOps = map[string]*kubeOperation{}
	}
	ctx, cancel := context.WithTimeout(parent, d)
	stop := context.AfterFunc(c.ctx, cancel)
	op := &kubeOperation{ctx: ctx, auth: auth, ai: ai, cancel: func() { stop(); cancel() }, decision: make(chan bool, 1),
		review: protocol.KubeReview{ID: protocol.ID("k8s"), Caller: caller, Context: b.Context, Query: q, Action: q.Resource}}
	if auth != nil {
		op.review.Session = auth.SessionID
	}
	c.kubeOps[op.review.ID] = op
	c.workers.Add(1)
	return op, nil
}
func (c *Core) endKube(op *kubeOperation) {
	op.cancel()
	c.mu.Lock()
	delete(c.kubeOps, op.review.ID)
	c.signalDomains(SnapshotDomains{Workspaces: true})
	c.mu.Unlock()
	c.workers.Done()
}
func (c *Core) checkKube(op *kubeOperation) error {
	if op.ctx.Err() != nil {
		return protocol.Fail("CANCELLED", "Kubernetes operation cancelled")
	}
	if err := c.checkWorkspaceGrant(op.auth); err != nil {
		return err
	}
	_, _, err := c.kubeTarget(op.review.Query, op.ai)
	return err
}
func (c *Core) kubeConfig(op *kubeOperation, b protocol.KubeBinding) (kube.Snapshot, error) {
	if err := c.checkKube(op); err != nil {
		return kube.Snapshot{}, err
	}
	data, err := c.db.KubeConfig(b.WorkspaceID, b.ID)
	if err != nil {
		return kube.Snapshot{}, protocol.Fail("PERMISSION_DENIED", "Cluster binding unavailable")
	}
	defer clear(data)
	var sealed kubeRecord
	if json.Unmarshal(data, &sealed) != nil || !sameKubeBinding(sealed.Binding, b) {
		return kube.Snapshot{}, protocol.Fail("CONFIG_CONFLICT", "Cluster binding mismatch")
	}
	resolved, err := kube.ResolveAuth(op.ctx, sealed.Config)
	if err != nil {
		return kube.Snapshot{}, err
	}
	if err := c.checkKube(op); err != nil {
		return kube.Snapshot{}, err
	}
	return resolved, nil
}
func (c *Core) kubeAudit(r protocol.KubeReview, action string) error {
	q := r.Query
	target := strings.Join([]string{q.WorkspaceID, q.ClusterID, q.Namespace, r.Action, q.Pod, q.Container, r.Deployment, r.Identity}, "/")
	if r.Action == "scale" {
		target += fmt.Sprintf("/%d->%d", r.Before, r.Desired)
	}
	return c.db.Activity(protocol.Activity{RequestID: r.ID, Caller: r.Caller, Method: "k8s." + action, ResourceID: target})
}
func (c *Core) approveKube(op *kubeOperation, r protocol.KubeReview, wait bool) error {
	action := "desktop"
	if op.ai {
		action = "auto"
	}
	if wait {
		deadline := time.Now().UTC().Add(time.Minute)
		r.ExpiresAt = deadline.Format(time.RFC3339Nano)
		c.mu.Lock()
		op.review = r
		op.waiting = true
		op.deadline = deadline
		c.signalDomains(SnapshotDomains{Workspaces: true})
		c.mu.Unlock()
		if c.notify != nil {
			c.notify("Kubernetes", "请在 AI 审批中核对集群操作")
		}
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		var failure error
		action = "approved"
		select {
		case <-op.ctx.Done():
			action = "cancelled"
			failure = protocol.Fail("CANCELLED", "Kubernetes review cancelled")
		case <-timer.C:
			action = "expired"
		case allow := <-op.decision:
			if !time.Now().Before(deadline) {
				action = "expired"
			} else if !allow {
				action = "rejected"
				failure = protocol.Fail("PERMISSION_DENIED", "Kubernetes request rejected")
			}
		}
		c.mu.Lock()
		op.waiting = false
		c.signalDomains(SnapshotDomains{Workspaces: true})
		c.mu.Unlock()
		if action == "expired" {
			failure = protocol.Fail("APPROVAL_EXPIRED", "Kubernetes review expired")
		}
		if failure != nil {
			if err := c.kubeAudit(r, action); err != nil {
				return err
			}
			return failure
		}
	}
	if err := c.checkKube(op); err != nil {
		return err
	}
	return c.kubeAudit(r, action)
}

func (c *Core) clusterEngine(b protocol.KubeBinding) (*redact.Engine, uint64) {
	c.privacyState.privacyMu.RLock()
	cfg := c.privacyState.privacy.Config
	engine := redact.New(cfg, nil)
	if current := c.privacyState.privacyEngineState; current != nil {
		engine.Detector = current.Detector
	}
	epoch := c.privacyState.privacyEpoch
	c.privacyState.privacyMu.RUnlock()
	if !cfg.Enabled() {
		engine.Config.Mode = "rules"
	}
	engine.Config.Secrets = true
	engine.HostID = b.ID
	return engine, epoch
}
