package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"wingsh/internal/kube"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/terminal"
)

// The operation registry owns lifetime and revocation. A separate per-stream
// gate serializes ownership changes with stdin, never with network reads.
type clusterStream struct {
	mu        sync.Mutex
	view      protocol.KubeStream
	taken     atomic.Bool
	reviewing bool
	wire      *kube.Stream
	binding   protocol.KubeBinding
	snap      kube.Snapshot
	screen    *terminal.Model
	guard     *secretProtection
	epoch     uint64
	logs      []string
	bytes     int
}

func (c *Core) OpenKubeStream(q protocol.KubeQuery) (protocol.KubeStream, error) {
	return c.openClusterStream(c.ctx, q, "desktop", false)
}
func (c *Core) openClusterStream(ctx context.Context, q protocol.KubeQuery, caller string, ai bool) (protocol.KubeStream, error) {
	var zero protocol.KubeStream
	if q.Resource != "follow" && q.Resource != "terminal" {
		return zero, protocol.Fail("INVALID_ARGUMENT", "Expected follow or terminal")
	}
	b, policy, err := c.kubeTarget(q, ai)
	if err != nil {
		return zero, err
	}
	// The RPC transport may exit after the initial response. Only the verified
	// project grant survives, not the request's privacy buffers or deadlines.
	parent := c.ctx
	if ai {
		parent = context.WithValue(parent, workspaceAuthorizationKey{}, workspaceAuthorization(ctx))
	}
	op, err := c.beginKube(parent, b, q, caller, ai, 10*time.Minute)
	if err != nil {
		return zero, err
	}
	stop := context.AfterFunc(ctx, op.cancel)
	started := false
	defer func() {
		if !started {
			stop()
			c.endKube(op)
		}
	}()
	snap, err := c.kubeConfig(op, b)
	if err != nil {
		return zero, err
	}
	r := op.review
	if q.Resource == "terminal" && q.Control {
		r.Action = "open_control"
	}
	// Logs require approval before any API access; interactive sessions
	// additionally show the exact running instance before opening exec.
	if q.Resource == "terminal" {
		r.Identity, err = kube.Instance(op.ctx, snap, q)
		if err != nil {
			return zero, err
		}
	}
	if err = c.approveKube(op, r, ai && policy == "confirm"); err != nil {
		return zero, err
	}
	if q.Resource == "follow" {
		r.Identity, err = kube.Instance(op.ctx, snap, q)
		if err != nil {
			return zero, err
		}
	}
	guard := c.secrets.guard.Load()
	if guard != nil && guard.locked {
		return zero, secretLocked()
	}
	engine, epoch := c.clusterEngine(b)
	wire, err := kube.OpenStream(op.ctx, snap, q, r.Identity)
	if err != nil {
		return zero, err
	}
	defer func() {
		if !started {
			wire.Close()
		}
	}()
	v := protocol.KubeStream{ID: r.ID, Query: q, Caller: caller, State: "running", Owner: "none", Truncated: q.Resource == "follow", Sequence: 1}
	st := &clusterStream{wire: wire, binding: b, snap: snap, guard: guard, epoch: epoch}
	if q.Resource == "terminal" {
		v.Columns, v.Rows = 100, 30
		st.screen, err = terminal.NewDisplay(100, 30)
		if err != nil {
			return zero, err
		}
		defer func() {
			if !started {
				st.screen.Close()
			}
		}()
		if ai && q.Control {
			v.Owner = "ai"
		} else if !ai {
			v.Owner = "desktop"
		}
	}
	if err = c.checkKube(op); err != nil {
		return zero, err
	}
	if !stop() || ctx.Err() != nil {
		return zero, protocol.Fail("CANCELLED", "Stream open cancelled")
	}
	st.view = v
	c.mu.Lock()
	op.review = r
	op.stream = st
	c.mu.Unlock()
	started = true
	go c.pumpCluster(op, st, engine)
	return v, nil
}

func (c *Core) clusterPrivacyValid(st *clusterStream) bool {
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	return st.epoch == c.privacyState.privacyEpoch && st.guard == c.secrets.guard.Load()
}

func (c *Core) pumpCluster(op *kubeOperation, st *clusterStream, engine *redact.Engine) {
	defer c.endKube(op)
	if st.screen != nil {
		defer st.screen.Close()
	}
	ctx, cancel := context.WithCancel(op.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, st.wire.Close)
	defer stop()
	finished := make(chan error, 1)
	go func() { finished <- c.consumeCluster(ctx, st, engine) }()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	state := "ended"
loop:
	for {
		select {
		case err := <-finished:
			if err != nil {
				state = "interrupted"
			}
			break loop
		case <-ticker.C:
			if c.checkKube(op) == nil && c.clusterPrivacyValid(st) {
				identity, err := kube.Instance(ctx, st.snap, op.review.Query)
				if err == nil && identity == op.review.Identity {
					continue
				}
			}
			state = "target_unavailable"
		case <-ctx.Done():
			state = "cancelled"
		}
		cancel()
		<-finished
		break
	}
	cancel()
	st.mu.Lock()
	st.view.State = state
	st.view.Gap = state != "ended"
	st.mu.Unlock()
	if err := c.kubeAudit(op.review, "stream_"+state); err != nil {
		c.mu.Lock()
		c.storageError = err.Error()
		c.mu.Unlock()
		return
	}
	// A short read-only drain window lets the caller collect the final page.
	select {
	case <-op.ctx.Done():
	case <-time.After(time.Minute):
	}
}

func (c *Core) consumeCluster(ctx context.Context, st *clusterStream, engine *redact.Engine) error {
	own := clusterSecrets(st.snap)
	var project *redact.SecretFilter
	if st.guard != nil {
		project = st.guard.projects[st.binding.WorkspaceID]
	}
	var first, second redact.SecretStream
	var ansi byte
	stream := redact.NewStream(engine)
	var cursor uint64
	total := 0
	var partial []byte
	incomplete := errors.New("cluster output incomplete")
	defer first.Finish(own, false)
	defer second.Finish(project, false)
	appendLogs := func(data []byte, final bool) error {
		if len(data) == 0 && !final {
			return nil
		}
		if len(data) > 0 && stream.Last-cursor > 1024 {
			return incomplete
		}
		var events []protocol.OutputEvent
		if len(data) > 0 {
			events = []protocol.OutputEvent{{Seq: stream.Last + 1, Stream: "stdout", Text: string(data)}}
		}
		if err := stream.AppendContext(ctx, events, stream.First, final); err != nil {
			return err
		}
		for cursor < stream.Safe {
			page, err := stream.Page(cursor, stream.First)
			if err != nil || page.ModelPartial || page.NextAfter <= cursor {
				return incomplete
			}
			st.mu.Lock()
			for _, event := range page.Events {
				st.logs = append(st.logs, event.Text)
				st.bytes += len(event.Text)
				st.view.NextAfter++
				for len(st.logs) > 512 || st.bytes > 256<<10 {
					st.bytes -= len(st.logs[0])
					st.logs[0] = ""
					st.logs = st.logs[1:]
				}
			}
			st.mu.Unlock()
			cursor = page.NextAfter
			stream.DiscardBefore(cursor + 1)
		}
		return nil
	}
	err := st.wire.Pump(ctx, func(raw []byte) error {
		total += len(raw)
		if total > 4<<20 || !c.clusterPrivacyValid(st) {
			return incomplete
		}
		raw = append(partial, raw...)
		partial = nil
		for n := 0; n < 3 && len(raw) > 0 && !utf8.Valid(raw); n++ {
			partial = append([]byte{raw[len(raw)-1]}, partial...)
			raw = raw[:len(raw)-1]
		}
		if !utf8.Valid(raw) {
			return incomplete
		}
		mask := func(part []byte) []byte { return second.Push(project, first.Push(own, part, false), false) }
		if st.screen != nil {
			return st.screen.Append(terminalChunk(raw, &ansi, mask))
		}
		data := mask([]byte(redact.StripANSIChunk(string(raw), &ansi)))
		return appendLogs(data, false)
	})
	if err != nil {
		return err
	}
	if len(partial) > 0 || ansi != 0 || ctx.Err() != nil || !c.clusterPrivacyValid(st) {
		return incomplete
	}
	if st.screen != nil {
		return nil
	}
	// Only a clean log EOF can release unmatched prefixes. Feed the first
	// filter's tail through the second before finalizing the pending line.
	tail := second.Push(project, first.Finish(own, true), false)
	tail = append(tail, second.Finish(project, true)...)
	if err = appendLogs(tail, true); err != nil {
		return err
	}
	if stream.Last != cursor {
		return incomplete
	}
	return nil
}

func (c *Core) KubeStreams(workspace, cluster string) []protocol.KubeStream {
	var streams []*clusterStream
	c.mu.Lock()
	for _, op := range c.kubeOps {
		if op.stream != nil && op.ctx.Err() == nil && op.review.Query.WorkspaceID == workspace && op.review.Query.ClusterID == cluster {
			streams = append(streams, op.stream)
		}
	}
	c.mu.Unlock()
	views := []protocol.KubeStream{}
	for _, st := range streams {
		st.mu.Lock()
		views = append(views, st.view)
		st.mu.Unlock()
	}
	return views
}

func (c *Core) KubeStreamAction(p protocol.KubeStreamRequest) (protocol.KubeStream, error) {
	return c.clusterAction(c.ctx, p, false)
}
func (c *Core) clusterLookup(ctx context.Context, p protocol.KubeStreamRequest, ai bool) (*kubeOperation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	op := c.kubeOps[p.ID]
	if op == nil || op.stream == nil || op.ctx.Err() != nil || op.review.Query.WorkspaceID != p.WorkspaceID ||
		ai && (!op.ai || op.stream.taken.Load() || !sameWorkspaceAuthorization(workspaceAuthorization(ctx), op.auth)) {
		return nil, protocol.Fail("PERMISSION_DENIED", "Stream unavailable, revoked or taken over")
	}
	return op, nil
}

func (c *Core) clusterAction(ctx context.Context, p protocol.KubeStreamRequest, ai bool) (protocol.KubeStream, error) {
	var zero protocol.KubeStream
	op, err := c.clusterLookup(ctx, p, ai)
	if err != nil {
		return zero, err
	}
	st := op.stream
	if err = c.checkKube(op); err != nil {
		return zero, err
	}
	denied := protocol.Fail("PERMISSION_DENIED", "Stream action or ownership invalid")
	if p.Action == "control" {
		st.mu.Lock()
		if !ai || st.screen == nil || st.reviewing || st.view.Owner != "none" || st.view.State != "running" {
			st.mu.Unlock()
			return zero, denied
		}
		st.reviewing = true
		st.mu.Unlock()
		defer func() { st.mu.Lock(); st.reviewing = false; st.mu.Unlock() }()
		review, e := c.beginKube(ctx, st.binding, op.review.Query, op.review.Caller, true, 65*time.Second)
		if e != nil {
			return zero, e
		}
		defer c.endKube(review)
		stop := context.AfterFunc(op.ctx, review.cancel)
		defer stop()
		r := review.review
		r.Action = "control"
		r.Identity = op.review.Identity + " / " + p.ID
		if err = c.approveKube(review, r, st.binding.TerminalPolicy == "confirm"); err != nil {
			return zero, err
		}
	}
	if p.Action == "input" {
		st.mu.Lock()
		v := st.view
		st.mu.Unlock()
		if ai && v.Owner != "ai" || !ai && v.Owner != "desktop" || v.Sequence != p.Sequence || v.State != "running" {
			return zero, denied
		}
	}
	if p.Action == "input" || p.Action == "control" {
		if st.screen == nil {
			return zero, denied
		}
		identity, e := kube.Instance(op.ctx, st.snap, op.review.Query)
		if e != nil || identity != op.review.Identity {
			op.cancel()
			return zero, protocol.Fail("CONFIG_CONFLICT", "Container instance changed or unavailable")
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if ai && st.taken.Load() || op.ctx.Err() != nil || ctx.Err() != nil {
		return zero, denied
	}
	v := st.view
	if p.Action == "close" {
		op.cancel()
		v.State = "closed"
		return v, c.kubeAudit(op.review, "close")
	}
	if !c.clusterPrivacyValid(st) {
		op.cancel()
		return zero, protocol.Fail("REDACTION_CONFIG_CHANGED", "Stream closed; protection settings changed")
	}
	if p.Action == "read" {
		if st.screen != nil {
			st.mu.Unlock()
			v, err = c.projectPod(ctx, st, v, p.After, ai)
			st.mu.Lock()
			if err != nil {
				return zero, err
			}
			if ai && st.taken.Load() || op.ctx.Err() != nil || !c.clusterPrivacyValid(st) {
				return zero, denied
			}
		} else {
			if p.After > v.NextAfter {
				return zero, protocol.Fail("INVALID_ARGUMENT", "Cursor beyond log tail")
			}
			start := v.NextAfter - uint64(len(st.logs))
			v.Gap = v.Gap || p.After < start
			v.Text = strings.Join(st.logs[max(start, p.After)-start:], "")
		}
		return v, nil
	}
	if v.State != "running" || st.screen == nil {
		return zero, denied
	}
	switch p.Action {
	case "resize":
		if ai || v.Owner != "desktop" || p.Sequence != v.Sequence || !terminal.ValidSize(p.Columns, p.Rows) {
			return zero, denied
		}
		if v.Columns == p.Columns && v.Rows == p.Rows {
			return v, nil
		}
		if err = st.wire.Resize(op.ctx, p.Columns, p.Rows); err != nil {
			op.cancel()
			return zero, err
		}
		if err = st.screen.Resize(p.Columns, p.Rows); err != nil {
			op.cancel()
			return zero, err
		}
		st.view.Columns, st.view.Rows = p.Columns, p.Rows
	case "control":
		if !ai || v.Owner != "none" {
			return zero, denied
		}
		st.view.Owner = "ai"
	case "takeover":
		if ai {
			return zero, denied
		}
		st.taken.Store(true)
		st.view.Owner = "desktop"
		st.view.Sequence++
		if err = c.kubeAudit(op.review, "desktop_takeover"); err != nil {
			op.cancel()
			return zero, err
		}
	case "input":
		if ai && v.Owner != "ai" || !ai && v.Owner != "desktop" || p.Sequence != v.Sequence || len(p.Input) < 1 || len(p.Input) > 4096 || !utf8.ValidString(p.Input) {
			return zero, denied
		}
		if err = c.checkKube(op); err != nil {
			return zero, err
		}
		if err = c.kubeAudit(op.review, "input_"+v.Owner); err != nil {
			return zero, err
		}
		st.view.Sequence++
		if err = st.wire.Input(op.ctx, p.Input); err != nil {
			op.cancel()
			return zero, err
		}
	default:
		return zero, denied
	}
	return st.view, nil
}
