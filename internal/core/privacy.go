package core

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"wingsh/internal/privacymodel"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

// privacyRuntime publishes policy under privacyWrite then privacyMu.
// Operations that also need host state acquire Core.mu after those locks.
type privacyRuntime struct {
	privacyStats       *privacyTelemetry
	privacyMu          sync.RWMutex
	privacyWrite       sync.Mutex
	privacy            store.AppPrivacy
	privacyEpoch       uint64
	privacyMapper      *redact.Mapper
	privacyMapperEpoch uint64
	privacyEngineState *redact.Engine
	privacyModel       privacyModelManager
}

// Hold privacyMu through the final authorization check. Both configuration
// changes and alias resets invalidate projections created before this point.
func (s *privacyRuntime) matchesLocked(revision int64, epoch uint64) bool {
	return s.privacy.Revision == revision && s.privacyEpoch == epoch
}

// PrivacySummary is safe for the desktop snapshot: no terms or alias map.
type PrivacySummary struct {
	ProcessID       string `json:"process_id"`
	MappingEpoch    uint64 `json:"mapping_epoch"`
	StatsGeneration uint64 `json:"stats_generation"`
	SessionHits     int64  `json:"session_hits"`
	SessionRestore  int64  `json:"session_restore"`
	SessionBlocked  int64  `json:"session_blocked"`
	ActiveEntities  int    `json:"active_entities"`
	EventSeq        uint64 `json:"event_seq"`
	Mode            string `json:"mode"`
	Scope           string `json:"scope"`
	AliasTTLHours   int    `json:"alias_ttl_hours"`
	Revision        int64  `json:"revision"`
}

type privacyState struct {
	config redact.Config
	engine *redact.Engine
	epoch  uint64
}

// Lock order: host gates -> privacyWrite -> privacyMu -> mu. Database writes
// hold neither publication lock nor registry lock; inference holds none of them.
// Caller holds privacyMu. Host membership is sampled under mu.
func (c *Core) privacyFor(host string) privacyState {
	c.mu.Lock()
	effective := c.privacyEffective(host)
	config := c.privacyState.privacy.Config
	if !effective {
		config.Mode = "off"
	}
	engine := redact.Engine{Config: config, Map: c.privacyState.privacyMapper}
	if c.privacyState.privacyEngineState != nil {
		engine = *c.privacyState.privacyEngineState
	}
	engine.Config = config
	engine.HostID = host
	projected := c.privacyProjection(&engine, host).WithHost(c.hostState.hosts[host])
	c.mu.Unlock()
	return privacyState{config: config, engine: projected, epoch: c.privacyState.privacyEpoch}
}

// Caller holds privacyMu and mu. Scope never changes host authorization.
func (c *Core) privacyEffective(host string) bool {
	h, exists := c.hostState.hosts[host]
	if !exists || !c.privacyState.privacy.Enabled() {
		return false
	}
	switch c.privacyState.privacy.Scope {
	case "all":
		return true
	case "production":
		return h.Production
	case "selected":
		i := sort.SearchStrings(c.privacyState.privacy.HostIDs, host)
		return i < len(c.privacyState.privacy.HostIDs) && c.privacyState.privacy.HostIDs[i] == host
	}
	return false
}

func (c *Core) privateAliasesEnabled() bool {
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range c.hostState.hosts {
		if c.privacyEffective(id) {
			return true
		}
	}
	return false
}

// Caller holds c.mu; the immutable engine copy may be used after unlocking.
func (c *Core) privacyProjection(e *redact.Engine, id string) *redact.Engine {
	copy := *e
	copy.HostID = id
	copy.HiddenExtras = append([]string{}, e.HiddenExtras...)
	var targets []string
	if e.Config.HideHostMeta || e.Config.Network {
		seen := map[string]bool{}
		for hop := c.hostState.hosts[id].JumpHostID; hop != "" && !seen[hop]; hop = c.hostState.hosts[hop].JumpHostID {
			seen[hop] = true
			copy.HiddenExtras = append(copy.HiddenExtras, e.Hidden(c.hostState.hosts[hop])...)
			targets = append(targets, c.hostState.hosts[hop].Address)
		}
	}
	return copy.WithNetworkTargets(targets...)
}

func (c *Core) AppPrivacy() store.AppPrivacy {
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	v := c.privacyState.privacy
	v.CustomTerms = append([]string{}, v.CustomTerms...)
	v.HostIDs = append([]string{}, v.HostIDs...)
	v.AllowTerms = append([]redact.AllowTerm{}, v.AllowTerms...)
	return v
}
func (c *Core) SaveAppPrivacy(in store.AppPrivacy) (store.AppPrivacy, error) {
	in, err := store.NormalizePrivacy(in)
	if err != nil {
		return in, err
	}
	c.privacyState.privacyWrite.Lock()
	defer c.privacyState.privacyWrite.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return in, protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	saved, err := c.db.SaveAppPrivacy(in)
	if err != nil {
		return in, err
	}
	c.privacyState.privacyMu.Lock()
	c.publishPrivacy(saved)
	c.mu.Lock()
	c.signal()
	c.mu.Unlock()
	c.privacyState.privacyMu.Unlock()
	return saved, nil
}

// Caller holds privacyWrite and privacyMu; never publish a stale committed row.
func (c *Core) publishPrivacy(saved store.AppPrivacy) {
	if saved.Revision > c.privacyState.privacy.Revision {
		c.privacyState.privacy = saved
		if c.privacyState.privacyMapper != nil {
			c.privacyState.privacyMapper.SetIdleTTL(time.Duration(saved.AliasTTLHours) * time.Hour)
		}
		c.privacyState.privacyEngineState = c.privacyEngine(saved.Config, c.privacyState.privacyMapper)
	}
}

func (c *Core) pruneExpiredPrivacyMappings() {
	c.privacyState.privacyMu.RLock()
	mapper := c.privacyState.privacyMapper
	c.privacyState.privacyMu.RUnlock()
	if mapper == nil || mapper.PruneExpired() == 0 {
		return
	}
	c.mu.Lock()
	if !c.closed {
		c.signal()
	}
	c.mu.Unlock()
}
func (c *Core) PreviewPrivacy(in redact.Config, sample string) (string, error) {
	if len(sample) > 64<<10 {
		return "", protocol.Fail("INVALID_ARGUMENT", "预览最多 64 KiB")
	}
	in, err := redact.Normalize(in)
	if err != nil {
		return "", err
	}
	if !in.Enabled() {
		return sample, nil
	}
	ctx, cancel := context.WithTimeout(c.ctx, protocol.PrivacyReadTimeout)
	defer cancel()
	return c.privacyEngine(in, nil).Filter(ctx, sample)
}
func modelUnavailable() *protocol.Error {
	return protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "本地隐私模型未就绪；请修复模型或在桌面全局隐私设置中切回 rules")
}

func (c *Core) responseHost(req protocol.Request) string {
	var p struct {
		ID           string `json:"id"`
		Host         string `json:"host"`
		HostID       string `json:"host_id"`
		ConnectionID string `json:"connection_id"`
		RequestID    string `json:"request_id"`
	}
	if json.Unmarshal(req.Params, &p) != nil {
		return ""
	}
	if p.Host != "" {
		return p.Host
	}
	if p.HostID != "" {
		return p.HostID
	}
	c.mu.Lock()
	if p.RequestID != "" {
		if r := c.terminalState.terminalAttachRequests[p.RequestID]; r != nil {
			id := r.view.HostID
			c.mu.Unlock()
			return id
		}
		if id, ok := c.connectRequestHostLocked(p.RequestID); ok {
			c.mu.Unlock()
			return id
		}
	}
	if t := c.terminalState.terminals[p.ID]; t != nil {
		id := t.view.HostID
		c.mu.Unlock()
		return id
	}
	if conn := c.connectionState.connections[p.ID]; conn != nil {
		id := conn.view.HostID
		c.mu.Unlock()
		return id
	}
	if conn := c.connectionState.connections[p.ConnectionID]; conn != nil {
		id := conn.view.HostID
		c.mu.Unlock()
		return id
	}
	if t := c.jobState.tasks[p.ID]; t != nil {
		id := t.job.HostID
		c.mu.Unlock()
		return id
	}
	c.mu.Unlock()
	if p.ID != "" {
		if strings.HasPrefix(req.Method, "terminals.") {
			if v, err := c.db.TerminalSession(context.Background(), p.ID); err == nil {
				return v.Terminal.HostID
			}
		}
		j, _ := c.db.Job(p.ID)
		return j.HostID
	}
	return ""
}

// Caller holds privacyMu. Collect contexts under one host-state lock and build
// a single target matcher after releasing it; no detector runs under Core.mu.
func (c *Core) diagnosticPrivacy() (*redact.Engine, string) {
	c.mu.Lock()
	ids := []string{}
	for id := range c.hostState.hosts {
		if c.privacyEffective(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		c.mu.Unlock()
		return nil, ""
	}
	e := redact.Engine{Config: c.privacyState.privacy.Config, Map: c.privacyState.privacyMapper}
	if c.privacyState.privacyEngineState != nil {
		e = *c.privacyState.privacyEngineState
	}
	e.Config = c.privacyState.privacy.Config
	contexts := make([]redact.HostContext, 0, len(ids))
	for _, id := range ids {
		context := redact.HostContext{HostID: id}
		seen := map[string]bool{}
		for hop := id; hop != "" && !seen[hop]; hop = c.hostState.hosts[hop].JumpHostID {
			seen[hop] = true
			h := c.hostState.hosts[hop]
			context.Hidden = append(context.Hidden, e.Hidden(h)...)
			if e.Config.Network || e.Config.HideHostMeta {
				context.NetworkTargets = append(context.NetworkTargets, h.Address)
			}
		}
		contexts = append(contexts, context)
	}
	c.mu.Unlock()
	return e.WithHostContexts(contexts), ids[0]
}

// This is the last AI boundary, after dispatch AND activity persistence errors.
// Projection is by concrete protocol types; identifiers and digests stay intact.
func (c *Core) redactResponse(ctx context.Context, r *protocol.Response, req protocol.Request) {
	unlock := c.preparePrivateResponse(ctx, r, req)
	defer unlock()
	c.mu.Lock()
	hosts := make(map[string]protocol.Host, len(c.hostState.hosts))
	for id, h := range c.hostState.hosts {
		hosts[id] = h
	}
	c.mu.Unlock()
	metadata := map[string]*redact.RedactReport{}
	states := map[string]privacyState{}
	state := func(id string) privacyState {
		if p, ok := states[id]; ok {
			return p
		}
		p := c.privacyFor(id)
		states[id] = p
		return p
	}
	engines := map[string]*redact.Engine{}
	engine := func(id string) *redact.Engine {
		if e, ok := engines[id]; ok {
			return e
		}
		p := state(id)
		var projected *redact.Engine
		if p.config.Enabled() {
			r.Redacted = true
			metadata[id] = &redact.RedactReport{}
			projected = privacyAliasEngine(ctx, p.engine).WithReport(metadata[id])
		}
		engines[id] = projected
		return projected
	}
	var diagnostic *redact.Engine
	diagnosticReady := false
	diagnosticEngine := func() *redact.Engine {
		if diagnosticReady {
			return diagnostic
		}
		diagnosticReady = true
		var id string
		diagnostic, id = c.diagnosticPrivacy()
		if diagnostic != nil {
			r.Redacted = true
			if metadata[id] == nil {
				metadata[id] = &redact.RedactReport{}
			}
			diagnostic = privacyAliasEngine(ctx, diagnostic).WithReport(metadata[id])
		}
		return diagnostic
	}
	projectJob := func(j protocol.Job) protocol.Job {
		if e := engine(j.HostID); e != nil {
			return e.Job(j, hosts[j.HostID])
		}
		return j
	}
	projectConn := func(v protocol.Connection) protocol.Connection {
		if e := engine(v.HostID); e != nil {
			return e.Connection(v, hosts[v.HostID])
		}
		return v
	}
	projectTerm := func(v protocol.TerminalView) protocol.TerminalView {
		if e := engine(v.HostID); e != nil {
			return e.Terminal(v, hosts[v.HostID])
		}
		return v
	}
	switch v := r.Data.(type) {
	case protocol.Host:
		p := state(v.ID)
		if e := engine(v.ID); e != nil {
			r.Data = e.Host(v)
		} else {
			v.PrivacyMode = p.config.Mode
			r.Data = v
		}
	case protocol.Page[protocol.Host]:
		items := make([]protocol.Host, len(v.Items))
		for i, h := range v.Items {
			p := state(h.ID)
			if e := engine(h.ID); e != nil {
				h = e.Host(h)
			} else {
				h.PrivacyMode = p.config.Mode
			}
			items[i] = h
		}
		v.Items = items
		v.Redacted = r.Redacted
		r.Data = v
	case protocol.Job:
		r.Data = projectJob(v)
	case protocol.Page[protocol.Job]:
		items := make([]protocol.Job, len(v.Items))
		for i, j := range v.Items {
			items[i] = projectJob(j)
		}
		v.Items = items
		v.Redacted = r.Redacted
		r.Data = v
	case protocol.ConnectRequestResult:
		if v.Connection != nil {
			conn := projectConn(*v.Connection)
			v.Connection = &conn
		}
		if v.Error != nil {
			if e := engine(v.Request.HostID); e != nil {
				v.Error = e.Error(v.Error, e.Hidden(hosts[v.Request.HostID]))
			}
		}
		r.Data = v
	case protocol.Connection:
		r.Data = projectConn(v)
	case protocol.Page[protocol.Connection]:
		items := make([]protocol.Connection, len(v.Items))
		for i, j := range v.Items {
			items[i] = projectConn(j)
		}
		v.Items = items
		v.Redacted = r.Redacted
		r.Data = v
	case protocol.TerminalView:
		r.Data = projectTerm(v)
	case protocol.TerminalAttachResult:
		if v.Terminal != nil {
			term := projectTerm(*v.Terminal)
			v.Terminal = &term
		}
		if v.Error != nil {
			hid := ""
			if v.Terminal != nil {
				hid = v.Terminal.HostID
			} else if v.Request != nil {
				hid = v.Request.HostID
			}
			if e := engine(hid); e != nil {
				v.Error = e.Error(v.Error, e.Hidden(hosts[hid]))
			}
		}
		r.Data = v
	case protocol.Page[protocol.TerminalView]:
		items := make([]protocol.TerminalView, len(v.Items))
		for i, j := range v.Items {
			items[i] = projectTerm(j)
		}
		v.Items = items
		v.Redacted = r.Redacted
		r.Data = v
	case protocol.OutputPage:
		r.Redacted = v.Redacted
		r.ModelPartial = v.ModelPartial
	case protocol.ReportPage:
		r.Redacted = true
		r.ModelPartial = v.ModelPartial
	case protocol.FilePage:
		r.Redacted = v.Redacted
		r.ModelPartial = v.ModelPartial
	case protocol.Pulse:
		r.Redacted = v.Redacted
		r.ModelPartial = v.ModelPartial
	case protocol.TerminalRead:
		r.Redacted = v.Redacted
		r.ModelPartial = v.ModelPartial
	case map[string]any:
		// status has no single host. Only its human-readable diagnostic fields are
		// filtered, using all configured hosts; capability and version keys survive.
		copy := make(map[string]any, len(v))
		for k, x := range v {
			copy[k] = x
		}
		for _, key := range []string{"sleep_error", "prune_error", "storage_error"} {
			if text, ok := copy[key].(string); ok && text != "" {
				if e := diagnosticEngine(); e != nil {
					copy[key] = e.Text(text)
				}
			}
		}
		r.Data = copy
	}
	if r.Error != nil {
		if e := diagnosticEngine(); e != nil {
			r.Error = e.Error(r.Error, nil)
		}
	}
	request, _ := ctx.Value(privacyRequestKey{}).(*privacyRequest)
	if request != nil {
		metadataContext := ""
		if len(metadata) > 0 {
			// Serialize only the fully projected response. Original host/job
			// records must never become context for the desktop mapping list.
			text, err := json.Marshal(r)
			if err != nil {
				r.OK, r.Data = false, nil
				r.Error = protocol.Fail("INTERNAL_ERROR", "隐私响应无法序列化")
				return
			}
			metadataContext = string(text)
		}
		for id, report := range metadata {
			request.staged["metadata:"+id] = privacyDelivery{host: id, channel: "metadata", report: *report, contextText: metadataContext, contextSource: req.Method, revision: c.privacyState.privacy.Revision, epoch: c.privacyState.privacyEpoch}
		}
	}
}

func (c *Core) privacyEngine(config redact.Config, mapper *redact.Mapper) *redact.Engine {
	e := redact.New(config, mapper)
	if c.privacyState.privacyModel != nil {
		e.Detector = c.privacyState.privacyModel
	}
	return e
}
func (c *Core) PrivacyModelStatus() privacymodel.Status {
	if c.privacyState.privacyModel == nil {
		return privacymodel.Status{State: "error", Error: "本地模型管理器不可用"}
	}
	return c.privacyState.privacyModel.Status()
}
func (c *Core) InstallPrivacyModel() (privacymodel.Status, error) {
	if c.privacyState.privacyModel == nil {
		return c.PrivacyModelStatus(), modelUnavailable()
	}
	return c.privacyState.privacyModel.StartInstall()
}
func (c *Core) checkPrivacyModel(ctx context.Context) error {
	if c.privacyState.privacyModel == nil {
		return modelUnavailable()
	}
	return c.privacyState.privacyModel.Check(ctx)
}

type privacyModelManager interface {
	redact.Detector
	Check(context.Context) error
	Status() privacymodel.Status
	StartInstall() (privacymodel.Status, error)
	Close()
}

func (c *Core) snapshotPrivacy(host string) privacyState {
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	return c.privacyFor(host)
}

// Returns with a short publication lease held. Any changed revision or epoch is
// reprojected outside this lock; a continuously changing policy fails closed.
func (c *Core) preparePrivateResponse(ctx context.Context, r *protocol.Response, req protocol.Request) func() {
	for attempt := 0; attempt < 3; attempt++ {
		host := ""
		revision := int64(0)
		epoch := uint64(0)
		dataRead := false
		switch v := r.Data.(type) {
		case protocol.Pulse:
			host = v.HostID
			revision, epoch, dataRead = v.PrivacyRevision, v.PrivacyEpoch, true
		case protocol.FilePage:
			host = v.HostID
			revision, epoch, dataRead = v.PrivacyRevision, v.PrivacyEpoch, true
		case protocol.ReportPage:
			revision, epoch, dataRead = v.PrivacyRevision, v.PrivacyEpoch, true
		case protocol.OutputPage:
			host = c.responseHost(req)
			revision = v.PrivacyRevision
			epoch = v.PrivacyEpoch
			dataRead = true
		case protocol.TerminalRead:
			host = v.Terminal.HostID
			revision = v.PrivacyRevision
			epoch = v.PrivacyEpoch
			dataRead = true
		}
		state := c.snapshotPrivacy(host)
		if dataRead && (revision != state.config.Revision || epoch != state.epoch) {
			var err error
			switch r.Data.(type) {
			case protocol.Pulse:
				err = protocol.Fail("REDACTION_CONFIG_CHANGED", "采样期间隐私配置已变化，请重试")
			case protocol.FilePage:
				var p protocol.FileParams
				_ = json.Unmarshal(req.Params, &p)
				r.Data, err = c.FileRead(ctx, p, false)
			case protocol.ReportPage:
				err = protocol.Fail("REDACTION_CONFIG_CHANGED", "隐私配置已变化，请重新导出")
			case protocol.OutputPage:
				var p protocol.ListParams
				_ = json.Unmarshal(req.Params, &p)
				r.Data, err = c.outputContext(ctx, p, false)
			case protocol.TerminalRead:
				var p protocol.TerminalParams
				_ = json.Unmarshal(req.Params, &p)
				p.Wait = false
				p.Caller, p.SessionID, p.SessionToken = req.Caller, req.SessionID, req.SessionToken
				r.Data, err = c.TerminalRead(ctx, p, false)
			}
			if err != nil {
				r.OK = false
				r.Data = nil
				r.Error = asError(err)
			}
			continue
		}

		c.privacyState.privacyMu.RLock()
		if !dataRead || c.privacyState.matchesLocked(revision, epoch) {
			return c.privacyState.privacyMu.RUnlock
		}
		c.privacyState.privacyMu.RUnlock()
	}
	r.OK = false
	r.Data = nil
	r.Error = protocol.Fail("REDACTION_CONFIG_CHANGED", "隐私配置持续变化，请重试读取")
	c.privacyState.privacyMu.RLock()
	return c.privacyState.privacyMu.RUnlock
}

// initPrivacy runs before workers start. The caller cancels and closes the model on failure.
func (c *Core) initPrivacy(ctx context.Context) error {
	model, err := privacymodel.New(ctx, c.db.Directory())
	if err != nil {
		return err
	}
	c.privacyState.privacyModel = model
	config, err := c.db.AppPrivacy()
	if err != nil {
		return err
	}
	c.privacyState.privacy = config
	c.privacyState.privacyMapper = redact.NewMapper()
	c.privacyState.privacyMapper.SetIdleTTL(time.Duration(config.AliasTTLHours) * time.Hour)
	c.privacyState.privacyMapperEpoch = 1
	c.privacyState.privacyStats = newPrivacyTelemetry()
	c.privacyState.privacyEngineState = c.privacyEngine(config.Config, c.privacyState.privacyMapper)
	return nil
}

func (c *Core) closePrivacyModel() {
	if c.privacyState.privacyModel != nil {
		c.privacyState.privacyModel.Close()
	}
}
