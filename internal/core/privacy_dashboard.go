package core

import (
	"context"
	"fmt"
	"sort"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func (c *Core) privacySummary() PrivacySummary {
	s := PrivacySummary{Mode: c.privacyState.privacy.Mode, Scope: c.privacyState.privacy.Scope, AliasTTLHours: c.privacyState.privacy.AliasTTLHours, Revision: c.privacyState.privacy.Revision}
	t := c.privacyState.privacyStats
	if t == nil {
		return s
	}
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	s.ProcessID = t.process
	s.StatsGeneration = t.generation
	s.MappingEpoch = c.privacyState.privacyMapperEpoch
	s.SessionHits = t.hits
	s.SessionRestore = t.restored
	s.SessionBlocked = t.blocked
	s.EventSeq = t.seq
	s.ActiveEntities = c.privacyState.privacyMapper.CommittedCount()
	return s
}
func (c *Core) privacyHostNames() (map[string]PrivacyHostStat, int, error) {
	names := map[string]PrivacyHostStat{}
	protected := 0
	c.privacyState.privacyMu.RLock()
	c.mu.Lock()
	for id, h := range c.hostState.hosts {
		names[id] = PrivacyHostStat{HostID: id, HostName: h.Name}
		if c.privacyEffective(id) {
			protected++
		}
	}
	c.mu.Unlock()
	c.privacyState.privacyMu.RUnlock()
	deleted, err := c.db.DeletedHosts()
	if err != nil {
		return nil, 0, err
	}
	for _, h := range deleted {
		if _, ok := names[h.ID]; !ok {
			names[h.ID] = PrivacyHostStat{HostID: h.ID, HostName: h.Name, Deleted: true}
		}
	}
	return names, protected, nil
}
func (c *Core) PrivacyStats(window string) (PrivacyDashboard, error) {
	if window != "session" && window != "7d" && window != "30d" {
		return PrivacyDashboard{}, protocol.Fail("INVALID_ARGUMENT", "统计时间窗须为 session、7d 或 30d")
	}
	names, protected, err := c.privacyHostNames()
	if err != nil {
		return PrivacyDashboard{}, err
	}
	model := c.PrivacyModelStatus()
	backend := model.Backend
	t := c.privacyState.privacyStats
	t.flushMu.Lock()
	defer t.flushMu.Unlock()
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	days := 7
	if window == "30d" {
		days = 30
	}
	first := today.AddDate(0, 0, 1-days)
	previousFirst := first.AddDate(0, 0, -days)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	stored, guards, readErr := c.db.ReadPrivacyStats(ctx, previousFirst.Format(time.DateOnly), today.Format(time.DateOnly))
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	d := PrivacyDashboard{MappingEpoch: c.privacyState.privacyMapperEpoch, Window: window, ProcessID: t.process, StatsGeneration: t.generation, GeneratedAt: now, Timezone: fmt.Sprintf("%s (%s)", now.Location(), now.Format("MST -07:00")), RetentionDays: 90, ProtectedHosts: protected, ModelBackend: backend, PreviousStatus: "not_applicable", Health: t.health, DedupScope: "本次进程与隐私配置代际内去重；容量耗尽后停止跟踪新范围并提示统计不完整；终端按可见屏幕更新计次；排障包按成功生成计数；桌面读取与预览不计数", Categories: []PrivacyCategoryStat{}, Series: []PrivacyTrendPoint{}, Hosts: []PrivacyHostStat{}, Channels: []PrivacyChannelStat{}, GuardEvents: []PrivacyGuardEvent{}, LiveEvents: []PrivacyAirlockEvent{}}
	d.Health.PendingRows = len(t.pending) + len(t.pendingGuards)
	d.ModelState = model.State
	if readErr != nil {
		d.Health.Status = "degraded"
		d.Health.Incomplete = true
		d.Health.Error = "历史统计暂时无法读取，当前返回可用的内存统计"
	}
	d.Mapper.Entries, d.Mapper.Limit, d.Mapper.Bytes, d.Mapper.MaxBytes = c.privacyState.privacyMapper.Stats()
	combined := map[privacyStatKey]store.PrivacyStatRow{}
	if window == "session" {
		d.WindowIncludes = "本次进程，自上次清空起"
		for k, v := range t.session {
			combined[k] = v
		}
	} else {
		d.PreviousStatus = "no_data"
		d.WindowIncludes = "含今日，共 7 个本地自然日"
		if days == 30 {
			d.WindowIncludes = "含今日，共 30 个本地自然日"
		}
		for _, v := range stored {
			addStat(combined, v)
		}
		for _, v := range t.pending {
			addStat(combined, v)
		}
	}
	categories := map[string]*PrivacyCategoryStat{}
	for _, k := range []string{"secret", "host", "network", "pii", "custom"} {
		categories[k] = &PrivacyCategoryStat{Category: k}
	}
	channels := map[string]*PrivacyChannelStat{}
	for _, k := range []string{"job_output", "terminal", "file_read", "pulse", "report", "metadata"} {
		channels[k] = &PrivacyChannelStat{Channel: k}
	}
	series := map[string]*PrivacyTrendPoint{}
	hosts := map[string]*PrivacyHostStat{}
	for _, r := range combined {
		if window != "session" {
			if r.Day < previousFirst.Format(time.DateOnly) || r.Day > today.Format(time.DateOnly) {
				continue
			}
			if r.Day < first.Format(time.DateOnly) {
				d.PreviousStatus = "available"
				d.PreviousHits += r.Hits
				continue
			}
		}
		d.TotalHits += r.Hits
		d.TotalRestored += r.Restored
		d.TotalBlocked += r.Blocked
		cat := categories[r.Category]
		if cat != nil {
			cat.TotalHits += r.Hits
			switch r.Engine {
			case "rule":
				cat.RuleHits += r.Hits
			case "model_only":
				cat.ModelHits += r.Hits
				cat.ModelOnlyHits += r.Hits
			case "rule+model":
				cat.JointHits += r.Hits
			case "custom":
				cat.CustomHits += r.Hits
			}
		}
		switch r.Engine {
		case "rule":
			d.RuleHits += r.Hits
		case "model_only":
			d.ModelHits += r.Hits
			d.ModelOnlyHits += r.Hits
		case "rule+model":
			d.JointHits += r.Hits
		case "custom":
			d.CustomHits += r.Hits
		}
		if ch := channels[r.Channel]; ch != nil {
			ch.Hits += r.Hits
		}
		if hosts[r.HostID] == nil {
			h := names[r.HostID]
			h.HostID = r.HostID
			if h.HostName == "" {
				h.HostName = r.HostID
			}
			hosts[r.HostID] = &h
		}
		h := hosts[r.HostID]
		h.Hits += r.Hits
		h.Restored += r.Restored
		h.Blocked += r.Blocked
		if window != "session" {
			if series[r.Day] == nil {
				at, _ := time.ParseInLocation(time.DateOnly, r.Day, now.Location())
				series[r.Day] = &PrivacyTrendPoint{BucketStart: at}
			}
			v := series[r.Day]
			switch r.Engine {
			case "rule":
				v.RuleHits += r.Hits
			case "model_only":
				v.ModelHits += r.Hits
				v.ModelOnlyHits += r.Hits
			case "rule+model":
				v.JointHits += r.Hits
			case "custom":
				v.CustomHits += r.Hits
			}
			v.Restored += r.Restored
			v.Blocked += r.Blocked
		}
	}
	if readErr != nil && window != "session" {
		d.PreviousStatus = "no_data"
		d.PreviousHits = 0
	}
	for _, k := range []string{"secret", "host", "network", "pii", "custom"} {
		d.Categories = append(d.Categories, *categories[k])
	}
	for _, k := range []string{"job_output", "terminal", "file_read", "pulse", "report", "metadata"} {
		d.Channels = append(d.Channels, *channels[k])
	}
	if window == "session" {
		for _, b := range t.buckets {
			d.Series = append(d.Series, b)
		}
	} else {
		for _, b := range series {
			d.Series = append(d.Series, *b)
		}
	}
	sort.Slice(d.Series, func(i, j int) bool { return d.Series[i].BucketStart.Before(d.Series[j].BucketStart) })
	for _, h := range hosts {
		d.Hosts = append(d.Hosts, *h)
	}
	sort.Slice(d.Hosts, func(i, j int) bool {
		if d.Hosts[i].Hits != d.Hosts[j].Hits {
			return d.Hosts[i].Hits > d.Hosts[j].Hits
		}
		return d.Hosts[i].HostID < d.Hosts[j].HostID
	})
	guards = append(guards, t.pendingGuards...)
	sort.SliceStable(guards, func(i, j int) bool { return guards[i].CreatedAt.After(guards[j].CreatedAt) })
	for _, g := range guards {
		if window != "session" && g.CreatedAt.Before(first) {
			continue
		}
		if window == "session" && g.CreatedAt.Before(t.started) {
			continue
		}
		d.GuardEvents = append(d.GuardEvents, PrivacyGuardEvent{ID: g.ID, CreatedAt: g.CreatedAt, HostID: g.HostID, HostName: names[g.HostID].HostName, Reason: g.Reason, Channel: g.Channel})
		if len(d.GuardEvents) >= 50 {
			break
		}
	}
	for _, e := range t.live {
		e.HostName = names[e.HostID].HostName
		d.LiveEvents = append(d.LiveEvents, e)
	}
	d.LiveLatestSeq = t.seq
	if len(t.live) > 0 {
		d.LiveOldestSeq = t.live[0].Seq
	} else {
		d.LiveOldestSeq = t.seq + 1
	}
	return d, nil
}
func (c *Core) PrivacyMappings(q PrivacyMappingQuery) (PrivacyMappingPage, error) {
	if q.Offset < 0 || q.Limit < 0 {
		return PrivacyMappingPage{}, protocol.Fail("INVALID_ARGUMENT", "分页参数不能为负数")
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.Limit > 100 {
		q.Limit = 100
	}
	switch q.Category {
	case "", "secret", "host", "network", "pii", "custom":
	default:
		return PrivacyMappingPage{}, protocol.Fail("INVALID_ARGUMENT", "未知隐私分类")
	}
	names, _, err := c.privacyHostNames()
	if err != nil {
		return PrivacyMappingPage{}, err
	}
	t := c.privacyState.privacyStats
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	entries, total := c.privacyState.privacyMapper.ListEntries(q.HostID, q.Category, q.Alias, q.Offset, q.Limit)
	p := PrivacyMappingPage{MappingEpoch: c.privacyState.privacyMapperEpoch, ProcessID: t.process, StatsGeneration: t.generation, Pagination: "实时列表，更新可能改变分页位置", Total: total, HasMore: q.Offset+len(entries) < total, Items: []PrivacyMappingEntry{}}
	for _, v := range entries {
		hosts := []string{}
		for _, id := range v.HostIDs {
			name := names[id].HostName
			if name == "" {
				name = id
			}
			hosts = append(hosts, name)
		}
		p.Items = append(p.Items, PrivacyMappingEntry{RuleID: v.RuleID, Score: v.Score, Context: v.Context, HostsTruncated: v.HostsTruncated, Alias: v.Alias, Category: v.Category, OriginEngine: v.OriginEngine, HitCount: v.HitCount, RestoreCount: v.RestoreCount, Restricted: v.Restricted, HostIDs: append([]string(nil), v.HostIDs...), Hosts: hosts, LastSeenAt: v.LastSeenAt})
	}
	return p, nil
}
func (c *Core) RevealPrivacyMapping(alias string) (PrivacyMappingReveal, error) {
	t := c.privacyState.privacyStats
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	value, n, truncated, ok := c.privacyState.privacyMapper.Reveal(alias)
	if !ok {
		return PrivacyMappingReveal{}, protocol.Fail("NOT_FOUND", "代号不存在或没有已提交的替换记录")
	}
	return PrivacyMappingReveal{MappingEpoch: c.privacyState.privacyMapperEpoch, ProcessID: t.process, StatsGeneration: t.generation, Alias: alias, Value: value, Length: n, Truncated: truncated}, nil
}

// The AI dispatcher deliberately exposes no alias exception operation.
func (c *Core) AddPrivacyAllowFromAlias(alias, host string) (store.AppPrivacy, error) {
	unlock := c.lockHostPath(host)
	defer unlock()
	c.privacyState.privacyWrite.Lock()
	defer c.privacyState.privacyWrite.Unlock()
	c.mu.Lock()
	_, ok := c.hostState.hosts[host]
	closed := c.closed
	c.mu.Unlock()
	if !ok || closed {
		return store.AppPrivacy{}, protocol.Fail("NOT_FOUND", "目标主机不存在或应用正在退出")
	}
	term, err := c.privacyState.privacyMapper.ExceptionFromAlias(alias, host)
	if err != nil {
		return store.AppPrivacy{}, err
	}
	in := c.AppPrivacy()
	in.AllowTerms = append(in.AllowTerms, term)
	in, err = store.NormalizePrivacy(in)
	if err != nil {
		return store.AppPrivacy{}, err
	}
	if err = c.db.Activity(protocol.Activity{Method: "privacy.allow_alias", HostID: host}); err != nil {
		return store.AppPrivacy{}, err
	}
	saved, err := c.db.SaveAppPrivacy(in)
	if err != nil {
		return store.AppPrivacy{}, err
	}
	c.privacyState.privacyMu.Lock()
	c.publishPrivacy(saved)
	c.mu.Lock()
	c.signalDomains(SnapshotDomains{Privacy: true})
	c.mu.Unlock()
	c.privacyState.privacyMu.Unlock()
	return saved, nil
}
