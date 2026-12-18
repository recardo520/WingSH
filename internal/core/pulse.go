package core

import (
	"context"
	"encoding/json"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

type pulseSample struct {
	ctx  context.Context
	done chan struct{}
}

func (c *Core) inspectAllowed(host, kind string, gui bool) bool {
	if gui {
		return c.hostState.hosts[host].ID != ""
	}
	h := c.hostState.hosts[host]
	if !c.allowed(host) {
		return false
	}
	if inspectAutoAllowed(h, kind) {
		return true
	}
	g, ok := c.hostState.approvalGrants[host]
	return ok && c.grantHostValid(host, g) && inspectionGrantAllows(g, &protocol.InspectSpec{Kind: kind})
}
func (c *Core) Pulse(ctx context.Context, p protocol.PulseParams, gui bool) (protocol.Pulse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.Pulse{}, err
	}
	ctx, releaseAliases := privacyAliasContext(ctx)
	defer releaseAliases()
	remote, host, e := c.fileConnection(protocol.FileParams{ConnectionID: p.ConnectionID}, gui, workspaceAuthorization(ctx))
	if e != nil {
		return protocol.Pulse{}, e
	}
	if e = c.fileScope(host, p.WorkspaceID); e != nil {
		return protocol.Pulse{}, e
	}
	for {
		c.mu.Lock()
		if c.closed || ctx.Err() != nil {
			c.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return protocol.Pulse{}, err
			}
			return protocol.Pulse{}, protocol.Fail("RESOURCE_BUSY", "应用正在退出")
		}
		lc := c.connectionState.connections[p.ConnectionID]
		if lc == nil || lc.conn != remote || lc.view.State != "ready" {
			c.mu.Unlock()
			return protocol.Pulse{}, protocol.Fail("CONNECTION_UNAVAILABLE", "连接已变化，请重新连接后采样")
		}
		if !c.inspectAllowed(host, "pulse", gui) {
			c.mu.Unlock()
			return protocol.Pulse{}, protocol.Fail("PERMISSION_DENIED", "主机脉搏须先在桌面授权 pulse 巡检能力")
		}
		if c.hostState.pulseHosts == nil {
			c.hostState.pulseHosts = map[string]*pulseSample{}
		}
		if previous := c.hostState.pulseHosts[host]; previous != nil {
			c.mu.Unlock()
			if previous.ctx.Err() == nil {
				return protocol.Pulse{}, protocol.Fail("BUSY", "同一主机已有采样，本轮跳过")
			}
			// Cancellation acknowledges the request before SSH teardown finishes.
			// A new page waits for that teardown, then revalidates admission.
			select {
			case <-previous.done:
				continue
			case <-ctx.Done():
				return protocol.Pulse{}, ctx.Err()
			case <-c.ctx.Done():
				return protocol.Pulse{}, context.Canceled
			}
		}
		sample := &pulseSample{ctx: ctx, done: make(chan struct{})}
		c.hostState.pulseHosts[host] = sample
		c.workers.Add(1)
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			delete(c.hostState.pulseHosts, host)
			close(sample.done)
			c.mu.Unlock()
			c.workers.Done()
		}()
		break
	}
	baseCtx := ctx
	if c.ctx != nil {
		var stop context.CancelFunc
		baseCtx, stop = context.WithCancel(ctx)
		defer stop()
		unregister := context.AfterFunc(c.ctx, stop)
		defer unregister()
	}

	sampleCtx, cancel := context.WithTimeout(baseCtx, 8*time.Second)
	raw, e := remote.InspectPulseReadOnly(sampleCtx)
	cancel()
	if err := baseCtx.Err(); err != nil {
		return protocol.Pulse{}, err
	}
	page := protocol.Pulse{HostID: host, State: "skipped", SampledAt: time.Now().UTC()}
	state := c.requestPrivacy(ctx, host)
	c.mu.Lock()
	allowed := !c.closed && c.inspectAllowed(host, "pulse", gui)
	c.mu.Unlock()
	if !allowed {
		return protocol.Pulse{}, protocol.Fail("PERMISSION_DENIED", "采样期间巡检权限已收回")
	}
	page.PrivacyRevision, page.PrivacyEpoch = state.config.Revision, state.epoch
	var report redact.RedactReport
	engine := state.engine.WithReport(&report)
	if e != nil {
		page.Message = c.secrets.filter(host).Mask(e.Error())
		if !gui && state.config.Enabled() {
			page.Message, e = engine.Filter(ctx, page.Message)
			if e != nil {
				return protocol.Pulse{}, e
			}
			page.Redacted = true
			page.ModelPartial = report.ModelPartial
		}
		if !gui && page.Redacted {
			c.stagePrivacy(ctx, privacyDelivery{host: host, channel: "pulse", id: host, revision: state.config.Revision, epoch: state.epoch, report: report, contextText: page.Message + "\n" + page.Text})
		}
		return c.pulseResult(page, state, p, gui)
	}
	var result protocol.InspectResult
	if e = json.Unmarshal(raw, &result); e != nil {
		return page, protocol.Fail("PROTOCOL_MISMATCH", "脉搏结果格式无效")
	}
	page.State = result.State
	page.SampledAt = result.SampledAt
	page.Text = c.secrets.filter(host).Mask(string(raw))
	c.mu.Lock()
	allowed = c.inspectAllowed(host, "pulse", gui) && !c.closed
	c.mu.Unlock()
	if !allowed {
		return protocol.Pulse{}, protocol.Fail("PERMISSION_DENIED", "采样期间巡检权限已收回")
	}
	if !gui && state.config.Enabled() {
		page.Text, e = engine.Filter(ctx, page.Text)
		if e != nil {
			return protocol.Pulse{}, e
		}
		page.Redacted = true
		page.ModelPartial = report.ModelPartial
	}
	if !gui && page.Redacted {
		c.stagePrivacy(ctx, privacyDelivery{host: host, channel: "pulse", id: host, revision: state.config.Revision, epoch: state.epoch, report: report, contextText: page.Message + "\n" + page.Text})
	}
	return c.pulseResult(page, state, p, gui)
}

func (c *Core) pulseResult(page protocol.Pulse, state privacyState, p protocol.PulseParams, gui bool) (protocol.Pulse, error) {
	if e := c.fileScope(page.HostID, p.WorkspaceID); e != nil {
		return protocol.Pulse{}, e
	}
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.inspectAllowed(page.HostID, "pulse", gui) {
		return protocol.Pulse{}, protocol.Fail("PERMISSION_DENIED", "采样期间巡检权限已收回")
	}
	if !gui && (state.config.Revision != c.privacyState.privacy.Revision || state.epoch != c.privacyState.privacyEpoch || state.config.Enabled() != c.privacyEffective(page.HostID)) {
		return protocol.Pulse{}, protocol.Fail("REDACTION_CONFIG_CHANGED", "采样期间隐私配置已变化，请重新采样")
	}
	return page, nil
}
