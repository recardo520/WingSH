package core

import (
	"context"
	"errors"
	"hash/fnv"
	"sync"
	"time"

	"wingsh/internal/output"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

// jobRuntime holds admission, scheduling and audit queues under Core.mu.
// Submission gates precede Core.mu; tasks own their output and persistence locks.
type jobRuntime struct {
	tasks             map[string]*task
	submissions       [64]sync.Mutex
	reservations      map[string]jobReservation
	active            map[string]*task
	recent            []*task
	deadlines         deadlineHeap
	scheduler         jobScheduler
	pendingTaskAudits map[string]string
	pendingActivities []protocol.Activity
	auditWake         chan struct{}
	auditErr          error
}

// A pending SQLite insert must pin the connection just like a published task.
// The registry lock covers the handoff, including release on commit failure.
type jobReservation struct {
	host, connection string
	bytes            int
}

func (s *jobRuntime) reserveLocked(j protocol.Job, size int) {
	s.reservations[j.ID] = jobReservation{host: j.HostID, connection: j.ConnectionID, bytes: size}
}
func (s *jobRuntime) releaseLocked(id string) { delete(s.reservations, id) }

func (s *jobRuntime) checkQuotaLocked(host string, size int) error {
	queued, scriptBytes := 0, size
	for _, r := range s.reservations {
		scriptBytes += r.bytes
		if r.host == host {
			queued++
		}
	}
	for _, t := range s.active {
		if !t.job.Terminal() {
			scriptBytes += len(t.script)
		}
		if t.job.HostID == host && !t.job.Terminal() && t.job.State != "running" && t.job.State != "cancelling" {
			queued++
		}
	}
	if scriptBytes > 128<<20 {
		return protocol.Fail("QUOTA_EXCEEDED", "活动及待审批脚本总量超过 128 MiB")
	}
	if queued >= 20 {
		return protocol.Fail("QUOTA_EXCEEDED", "每主机最多 20 个待审批或排队任务")
	}
	return nil
}

type task struct {
	secretUse                     *secretChange
	secretApproved, rememberScope bool
	secretProjection              *redact.SecretFilter
	secretStreams                 map[string]*redact.SecretStream
	workspaceAuthorization        *store.WorkspaceSession
	outputLog                     *store.OutputWriter
	restoredAliases               int
	sourceHostIDs                 []string
	redactMu                      sync.Mutex
	redactStream                  *redact.Stream
	redactRevision                int64
	redactEpoch                   uint64
	redactVersion                 string
	decodeMu                      sync.Mutex
	outputSealed                  bool
	decoders                      map[string]*output.Decoder
	job                           protocol.Job
	finalizing                    bool
	authorizing                   bool
	cancelPending                 bool
	commitFailed                  bool
	cancelAuditFailed             bool
	script                        string
	execution                     protocol.Execution
	host                          protocol.Host
	cancel                        chan struct{}
	output                        eventRing
	outputMu                      sync.Mutex
	persistMu                     sync.Mutex
	changed                       chan struct{}
	heapIndex                     int
	inHeap                        bool
	oldestOrder                   uint64
	retired                       bool
	busy                          bool
	queued                        bool
	approvalDeadline              *taskDeadline
	retentionDeadline             *taskDeadline
	bytes                         int
	seq                           uint64
	delivered                     uint64
}

// save is called with mu held and returns with mu held. Per-task persistence
// serializes snapshots; disk I/O never holds the registry mutex.
func (c *Core) save(t *task, event string, script *string) error {
	var body *string
	if script != nil {
		encoded, err := store.EncodeExecution(store.ExecutionRecord{Script: *script, Execution: t.execution, RestoredAliases: t.restoredAliases, SourceHostIDs: t.sourceHostIDs})
		if err != nil {
			return err
		}
		body = &encoded
	}
	return c.persistJob(t, nil, event, body)
}

// With Core.mu held on entry and return. A nil candidate is an evidence or
// audit checkpoint: take its snapshot *after* acquiring the per-job writer,
// so a delayed cancellation audit can never overwrite a newer terminal state.
func (c *Core) persistJob(t *task, candidate *protocol.Job, event string, body *string) error {
	from := t.job.State
	c.mu.Unlock()
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	c.mu.Lock()
	snapshot := cloneJobEvidence(t.job)
	if candidate != nil {
		if t.job.State != from {
			return context.Canceled
		}
		snapshot = *candidate
	}
	snapshot.UpdatedAt = time.Now().UTC()
	c.mu.Unlock()
	err := c.db.SaveJob(snapshot, event, body)
	c.mu.Lock()
	if err != nil {
		c.storageError = err.Error()
		if c.closed {
			c.jobState.auditErr = err
		}
		if candidate != nil && candidate.Terminal() && (from == "preparing" || from == "running" || from == "cancelling") {
			t.job.State = "unknown"
			t.job.Error = protocol.Fail("STORAGE_UNAVAILABLE", "终态保存失败，请核对远端执行结果")
			t.commitFailed = true
			c.retire(t)
		}
	} else {
		t.job.UpdatedAt = snapshot.UpdatedAt
		if candidate != nil {
			// Only dispatch authorization can race an immediate cancel signal.
			// Do not restore 'running' over 'cancelling'. Its audit follows us.
			if t.job.State != from {
				return context.Canceled
			}
			t.job.State, t.job.TerminationReason = snapshot.State, snapshot.TerminationReason
			t.job.Error, t.job.RemoteExitCode = snapshot.Error, snapshot.RemoteExitCode
			t.job.ExecEvidence = snapshot.ExecEvidence
		}
		if t.job.Terminal() {
			c.retire(t)
		}
	}
	c.signalTask(t)
	c.signalDomains(SnapshotDomains{Jobs: true})
	return err
}

// Reserve an unstarted transition while keeping its last committed view visible.
// Removing a queued task from scheduling does not release its admission quota.
func (c *Core) transitionUnstarted(t *task, state, reason string, taskErr *protocol.Error, event string) error {
	if t.finalizing || t.busy || (t.job.State != "pending_approval" && t.job.State != "queued") {
		return protocol.Fail("RESOURCE_BUSY", "任务已开始或正在提交状态")
	}
	next := cloneJobEvidence(t.job)
	next.State, next.TerminationReason, next.Error = state, reason, taskErr
	approval := t.job.State == "pending_approval" && (state == "queued" || state == "rejected")
	if !approval && state != "cancelled" && state != "failed" && state != "expired" {
		return protocol.Fail("INVALID_ARGUMENT", "无效的待执行任务状态变更")
	}
	t.finalizing = true
	c.jobState.scheduler.removeLocked(t)
	err := c.persistJob(t, &next, event, nil)
	t.finalizing = false
	if err != nil || state != "queued" {
		return err
	}
	if c.closed {
		return c.transitionUnstarted(t, "expired", "app_exit", nil, "app_exit")
	}
	if time.Now().After(t.job.ApprovalExpiresAt) {
		return c.transitionUnstarted(t, "expired", "", nil, "approval_expired")
	}
	if !t.cancelPending {
		c.jobState.scheduler.enqueueLocked(t)
	}
	return nil
}

// The slot claim is memory-only. runExec/runSFTPFile checkpoint it before
// remote preparation, and authorizeAction persists the dispatch boundary.
func (t *task) prepareLocked() {
	t.job.State = "preparing"
	t.busy = true
}

// Cancellation is an intent, not remote stop evidence. Signal immediately;
// serialize its audit independently of the host dispatch gate.
func (c *Core) requestCancel(t *task) {
	t.job.State = "cancelling"
	select {
	case t.cancel <- struct{}{}:
		t.job.CancelDelivered = true
	default:
	}
	c.signalTask(t)
}

// taskView projects the live delivery cursor without persisting an output
// update for every read. Callers hold mu; output storage remains independently
// synchronized and bounded.
func (c *Core) taskView(t *task) protocol.Job {
	j := cloneJobEvidence(t.job)
	if t.cancelAuditFailed {
		j.AuditWarning = protocol.Fail("STORAGE_UNAVAILABLE", "本地取消审计未能保存，请核对任务状态和远端停止证据")
	}
	t.outputMu.Lock()
	j.DeliveredThrough = t.delivered
	t.outputMu.Unlock()
	return j
}

// Evidence is updated under mu, while persisted snapshots are encoded outside it.
// Copy the mutable records before releasing the lock or publishing an older view.
func cloneJobEvidence(j protocol.Job) protocol.Job {
	if j.ExecEvidence != nil {
		e := *j.ExecEvidence
		j.ExecEvidence = &e
	}
	if j.FileEvidence != nil {
		e := *j.FileEvidence
		j.FileEvidence = &e
	}
	return j
}

func (c *Core) job(id string) (protocol.Job, error) { return c.jobContext(context.Background(), id) }

func (c *Core) jobContext(ctx context.Context, id string) (protocol.Job, error) {
	if t := c.jobState.tasks[id]; t != nil {
		return c.taskView(t), nil
	}
	c.mu.Unlock()
	j, err := c.db.JobContext(ctx, id)
	c.mu.Lock()
	if t := c.jobState.tasks[id]; t != nil {
		return c.taskView(t), nil
	}
	if store.IsNotFound(err) {
		err = protocol.Fail("NOT_FOUND", "任务不存在")
	}
	return j, err
}

// Called under mu. Tombstones carry enough ownership to check access before
// disclosing that a task was purged; other storage errors remain unchanged.
func (c *Core) jobAccessError(j protocol.Job, err error, gui bool, scope map[string]bool) error {
	if err != nil && !j.Purged {
		return err
	}
	if !gui && !c.allowed(j.HostID) {
		return protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
	}
	if scope != nil && !scope[j.HostID] {
		return protocol.Fail("NOT_FOUND", "当前授权项目中找不到该任务；跨项目访问须在 WingSH 桌面授权")
	}
	return err
}

func (c *Core) Approve(id, digest string, approve bool) (protocol.Job, error) {
	return c.approve(id, digest, approve, SecretDecision{}, nil)
}

func (c *Core) approve(id, digest string, approve bool, d SecretDecision, files map[string][]byte) (protocol.Job, error) {
	remember := d.Action == "job_remember"
	c.mu.Lock()
	t0 := c.jobState.tasks[id]
	hostID := ""
	if t0 != nil {
		hostID = t0.job.HostID
	}
	c.mu.Unlock()
	unlock := c.lockHostPath(hostID)
	defer unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.jobState.tasks[id]
	if t == nil || t.finalizing || t.job.State != "pending_approval" || t.job.ExecutionDigest != digest {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "审批已失效或摘要不匹配")
	}
	if time.Now().After(t.job.ApprovalExpiresAt) {
		err := c.transitionUnstarted(t, "expired", "", nil, "approval_expired")
		if err == nil && d.Action != "" {
			err = protocol.Fail("APPROVAL_EXPIRED", "机密使用审批已过期，未保存或执行")
		}
		return c.taskView(t), err
	}
	if !c.allowed(t.job.HostID) {
		return c.taskView(t), protocol.Fail("PERMISSION_DENIED", "此主机禁止执行")
	}
	if !c.trustMatches(t) {
		expired := protocol.Fail("APPROVAL_EXPIRED", "主机密钥已变化，原审批已失效")
		if err := c.transitionUnstarted(t, "expired", "host_key_changed", expired, "host_key_changed"); err != nil {
			return c.taskView(t), err
		}
		return c.taskView(t), expired
	}
	if c.closed || (approve && c.storageError != "") {
		return c.taskView(t), protocol.Fail("STORAGE_UNAVAILABLE", "任务受理已停止")
	}
	if d.Action != "" && (t.secretUse == nil || !t.secretUse.newScope()) {
		return protocol.Job{}, secretDenied()
	}
	if t.secretUse != nil && len(t.secretUse.missing()) > 0 && (approve || d.Action == "job_save") {
		if d.Action == "" {
			return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "请在 AI 审批中填写缺失的机密")
		}
		c.mu.Unlock()
		err := c.provisionJob(t, d, files)
		c.mu.Lock()
		if err != nil {
			return c.taskView(t), err
		}
		if t.job.State != "pending_approval" || c.closed || time.Now().After(t.job.ApprovalExpiresAt) {
			return c.taskView(t), protocol.Fail("APPROVAL_EXPIRED", "机密已保存，任务已失效，未授权执行")
		}
	} else if d.Action == "job_save" || len(d.Values)+len(files) != 0 {
		return protocol.Job{}, secretDenied()
	}
	state, reason := "rejected", ""
	if d.Action == "job_save" {
		state, reason = "cancelled", "secrets_saved_only"
	}
	if approve {
		state = "queued"
	}
	if err := c.transitionUnstarted(t, state, reason, nil, state); err != nil {
		return c.taskView(t), err
	}
	t.secretApproved, t.rememberScope = approve, remember
	c.schedule()
	return c.taskView(t), nil
}

func (c *Core) Cancel(id string, gui bool) (protocol.Job, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for {
		j, err := c.job(id)
		if err = c.jobAccessError(j, err, gui, nil); err != nil {
			return j, err
		}
		t := c.jobState.tasks[id]
		if j.Terminal() || j.State == "cancelling" || t == nil {
			return j, nil
		}
		if j.State == "pending_approval" || j.State == "queued" {
			if t.finalizing {
				// Win against enqueue even when approval is blocked in SQLite.
				t.cancelPending = true
				changed := c.taskChanged(t)
				c.mu.Unlock()
				<-changed
				c.mu.Lock()
				continue
			}
			err = c.transitionUnstarted(t, "cancelled", "user", nil, "cancel_requested")
			return c.taskView(t), err
		}
		if t.finalizing {
			return j, nil
		}
		c.requestCancel(t)
		err = c.queueTaskAudit(t, "cancel_requested")
		return c.taskView(t), err
	}
}

func (c *Core) Job(ctx context.Context, p protocol.ListParams, wait, gui bool) (protocol.Job, error) {
	scope, err := c.workspaceHostSet(p.WorkspaceID)
	if err != nil {
		return protocol.Job{}, err
	}
	for {
		c.mu.Lock()
		j, err := c.jobContext(ctx, p.ID)
		err = c.jobAccessError(j, err, gui, scope)
		changed := c.changed
		if t := c.jobState.tasks[p.ID]; t != nil {
			changed = c.taskChanged(t)
		}
		c.mu.Unlock()
		if err != nil || !wait || j.Terminal() {
			return j, err
		}
		select {
		case <-c.ctx.Done():
			return j, c.ctx.Err()
		case <-ctx.Done():
			j.WaitTimedOut = true
			return j, nil
		case <-changed:
		}
	}
}

func newJobRuntime() jobRuntime {
	return jobRuntime{
		tasks:             map[string]*task{},
		reservations:      map[string]jobReservation{},
		active:            map[string]*task{},
		scheduler:         jobScheduler{ready: make(map[string][]*task)},
		pendingTaskAudits: map[string]string{},
		auditWake:         make(chan struct{}, 1),
	}
}

func (c *Core) submissionGate(key string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return &c.jobState.submissions[h.Sum32()%uint32(len(c.jobState.submissions))]
}

// Caller holds the host gate and Core.mu. Cancellation is signalled before audit I/O;
// unstarted jobs remain protected by the same gate during persistence.
func (c *Core) revokeJobsForHostPolicyLocked(old, h protocol.Host) error {
	return c.revokeJobsLocked(func(t *task) bool {
		return t.job.HostID == h.ID && (h.Policy == "deny" || old.Policy == "auto" && h.Policy == "confirm" && t.job.State != "running" && t.job.State != "cancelling")
	})
}

func (c *Core) revokeJobsLocked(affected func(*task) bool) error {
	var updateErr error
	// Policy changes remain available with active connections. Revoke unstarted
	// work before releasing the host gate shared with start authorization.
	tasks := make([]*task, 0)
	for _, t := range c.jobState.tasks {
		if affected(t) && !t.job.Terminal() {
			tasks = append(tasks, t)
		}
	}
	revokedUnstarted := make([]*task, 0, len(tasks))
	revokedActive := make([]*task, 0, len(tasks))
	for _, t := range tasks {
		if t.job.Terminal() || t.finalizing {
			continue
		}
		if t.job.State == "pending_approval" || t.job.State == "queued" {
			c.jobState.scheduler.removeLocked(t)
			revokedUnstarted = append(revokedUnstarted, t)
		} else {
			c.requestCancel(t)
			revokedActive = append(revokedActive, t)
		}
	}
	// Broadcast active cancellations before touching disk; unstarted tasks
	// persist and retire synchronously so SQLite and memory cannot diverge.
	for _, t := range revokedActive {
		if e := c.queueTaskAudit(t, "permission_revoked"); e != nil {
			updateErr = errors.Join(updateErr, e)
		}
	}
	for _, t := range revokedUnstarted {
		if t.job.Terminal() || t.finalizing {
			continue
		}
		if e := c.transitionUnstarted(t, "cancelled", "permission_revoked", nil, "permission_revoked"); e != nil {
			updateErr = errors.Join(updateErr, e)
		}
	}
	return updateErr
}

// Runtime resource queries require Core.mu; admission and close use the same registry.
func (s *jobRuntime) activeCountLocked() int {
	n := len(s.reservations)
	for _, t := range s.tasks {
		if !t.job.Terminal() {
			n++
		}
	}
	return n
}
func (s *jobRuntime) connectionActiveCountLocked(id string) int {
	n := 0
	for _, r := range s.reservations {
		if r.connection == id {
			n++
		}
	}
	for _, t := range s.tasks {
		if t.job.ConnectionID == id && !t.job.Terminal() {
			n++
		}
	}
	return n
}
func (s *jobRuntime) connectionHasActiveLocked(id string) bool {
	return s.connectionActiveCountLocked(id) > 0
}
func (s *jobRuntime) hostHasUnresolvedLocked(id string) bool {
	for _, t := range s.tasks {
		if t.job.HostID == id && (t.job.Unresolved() || t.busy || t.finalizing) {
			return true
		}
	}
	return false
}
func (s *jobRuntime) endpointChangeBlockedLocked(id string) bool {
	for _, t := range s.tasks {
		if (t.job.HostID == id || t.host.JumpHostID == id) && !t.job.Terminal() {
			return true
		}
	}
	return false
}

// Signal every running job before the first potentially slow expiration write.
// Called with Core.mu held; transitionUnstarted releases it during persistence.
func (c *Core) stopJobsOnExit() error {
	var pending []*task
	for _, t := range c.jobState.tasks {
		if t.job.Terminal() || t.finalizing {
			continue
		}
		if t.job.State == "pending_approval" || t.job.State == "queued" {
			pending = append(pending, t)
		} else {
			c.requestCancel(t)
		}
	}
	var err error
	for _, t := range pending {
		if !t.job.Terminal() && !t.finalizing {
			err = errors.Join(err, c.transitionUnstarted(t, "expired", "app_exit", nil, "app_exit"))
		}
	}
	return err
}

// Caller holds the trust gate and Core.mu; queued work is invalidated before reconnect.
func (c *Core) expireJobsForHostTrustLocked(host string) error {
	var auditErr error
	stale := make([]*task, 0)
	for _, t := range c.jobState.tasks {
		if (t.job.HostID == host || t.host.JumpHostID == host) && !t.job.Terminal() && !t.finalizing && (t.job.State == "pending_approval" || t.job.State == "queued") && !c.trustMatches(t) {
			stale = append(stale, t)
		}
	}
	for _, t := range stale {
		if t.job.Terminal() || t.finalizing {
			continue
		}
		if e := c.transitionUnstarted(t, "expired", "host_key_changed", protocol.Fail("APPROVAL_EXPIRED", "主机密钥已变化，原审批已失效"), "host_key_changed"); e != nil {
			auditErr = errors.Join(auditErr, e)
		}
	}
	return auditErr
}
