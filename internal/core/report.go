package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

// reportRuntime guards report files and generation with reportMu.
type reportRuntime struct {
	reportMu       sync.Mutex
	reports        map[string]*reportExport
	reportBuilding bool
}

const reportLimit = 8 << 20
const reportInputLimit = 16 << 20
const reportPageBytes = 128 << 10

type reportExport struct {
	protection   *secretProtection
	text, mode   string
	jobs         []string
	workspace    string
	revision     int64
	epoch        uint64
	expires      time.Time
	truncated    bool
	gui          bool
	modelPartial bool
}

func (c *Core) reportJobs(ctx context.Context, ids []string, workspace string, gui bool) ([]protocol.Job, error) {
	if len(ids) == 0 || len(ids) > 20 {
		return nil, protocol.Fail("INVALID_ARGUMENT", "每份排障包须选择 1–20 个任务")
	}
	scope, err := c.workspaceHostSet(workspace)
	if err != nil {
		return nil, err
	}
	jobs := make([]protocol.Job, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		j, err := c.db.JobContext(ctx, id)
		c.mu.Lock()
		err = c.jobAccessError(j, err, gui, scope)
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}

// A bounded export is built from stored pages, never the online history cache.
// Only redacted text is retained, for five minutes and at most two reports.
func (c *Core) ReportStart(ctx context.Context, p protocol.ReportParams, gui bool) (protocol.ReportPage, error) {
	if err := c.reportState.begin(); err != nil {
		return protocol.ReportPage{}, err
	}
	defer c.reportState.finish()
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	jobs, err := c.reportJobs(ctx, p.JobIDs, p.WorkspaceID, gui)
	if err != nil {
		return protocol.ReportPage{}, err
	}
	c.privacyState.privacyMu.RLock()
	protection := c.secrets.guard.Load()
	config, epoch := c.privacyState.privacy.Config, c.privacyState.privacyEpoch
	c.privacyState.privacyMu.RUnlock()
	if config.Mode != "rules+model" {
		config.Mode = "rules"
	}
	config.Secrets, config.Network, config.HideHostMeta = true, true, true
	baseEngine := c.privacyEngine(config, redact.NewDisplayMapper())
	if config.Mode == "rules+model" {
		if err = c.checkPrivacyModel(ctx); err != nil {
			return protocol.ReportPage{}, err
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# WingSH 排障包\n\n脱敏档位：%s；展示占位符不可执行。\n生成时间：%s\n", config.Mode, time.Now().UTC().Format(time.RFC3339))
	truncated := false
	modelPartial := false
	appendText := func(s string) bool {
		if out.Len()+len(s) > reportLimit-1024 {
			truncated = true
			return false
		}
		out.WriteString(s)
		return true
	}
	input := 0
	reports := map[string]redact.RedactReport{}
	for _, j := range jobs {
		c.mu.Lock()
		h := c.hostState.hosts[j.HostID]
		engine := c.privacyProjection(baseEngine, j.HostID).WithHost(h)
		c.mu.Unlock()
		filter := c.secrets.filter(j.HostID)
		name, nameReport, e := engine.FilterWithReport(ctx, filter.Mask(j.Name))
		modelPartial = modelPartial || nameReport.ModelPartial
		if e != nil {
			return protocol.ReportPage{}, e
		}
		if !appendText(fmt.Sprintf("\n## 任务 %s\n\n名称：%s\n状态：%s\n创建时间：%s\n", j.ID, reportText(name), j.State, j.CreatedAt.UTC().Format(time.RFC3339))) {
			break
		}
		r := reports[j.HostID]
		r.Add(nameReport)
		reports[j.HostID] = r
		if j.RemoteExitCode != nil {
			appendText(fmt.Sprintf("退出码：%d\n", *j.RemoteExitCode))
		}
		script, e := c.db.Script(j.ID)
		if e != nil {
			if !store.IsNotFound(e) && asError(e).Code != "NOT_FOUND" {
				return protocol.ReportPage{}, e
			}
			appendText("\n脚本正文未保留。\n")
		} else {
			// A script can itself exceed the export input allowance. Never process
			// an arbitrary prefix as a complete secret-bearing document.
			if len(script) > reportInputLimit-input {
				truncated = true
				break
			}
			input += len(script)
			safe, scriptReport, e := engine.FilterWithReport(ctx, filter.Mask(script))
			modelPartial = modelPartial || scriptReport.ModelPartial
			if e != nil {
				return protocol.ReportPage{}, e
			}
			if !appendText("\n脚本：\n\n" + reportText(safe) + "\n") {
				break
			}
			r := reports[j.HostID]
			r.Add(scriptReport)
			reports[j.HostID] = r
		}
		appendText("\n输出：\n\n")
		stream := redact.NewStream(engine)
		var after, delivered uint64
		for {
			page, e := c.db.ReadOutput(ctx, j.ID, j.HostID, after)
			if e != nil {
				return protocol.ReportPage{}, e
			}
			cost := 0
			for _, ev := range page.Events {
				cost += len(ev.Text)
			}
			if cost > reportInputLimit-input {
				truncated = true
				break
			}
			input += cost
			final := page.Log != nil && page.Log.State == "complete" && page.NextAfter == page.Log.CommittedSeq
			maskSecretEvents(filter, page.Events)
			if e = stream.AppendContext(ctx, page.Events, 1, final); e != nil {
				return protocol.ReportPage{}, e
			}
			for {
				for delivered < stream.Safe {
					safe, pageReport, e := stream.PageWithReport(delivered, stream.First)
					modelPartial = modelPartial || pageReport.ModelPartial
					if e != nil {
						return protocol.ReportPage{}, e
					}
					if safe.NextAfter <= delivered {
						return protocol.ReportPage{}, protocol.Fail("INTERNAL_ERROR", "导出脱敏游标未前进")
					}
					for _, ev := range safe.Events {
						if !appendText(reportText(ev.Text)) {
							break
						}
						r := reports[j.HostID]
						for _, h := range pageReport.Hits {
							if h.Seq == ev.Seq {
								r.Hits = append(r.Hits, h)
							}
						}
						reports[j.HostID] = r
					}
					delivered = safe.NextAfter
					stream.DiscardBefore(delivered + 1)
					if truncated {
						break
					}
				}
				if truncated || !final || stream.Safe == stream.Last {
					break
				}
				previous := stream.Safe
				if e = stream.AppendContext(ctx, nil, 1, true); e != nil {
					return protocol.ReportPage{}, e
				}
				if stream.Safe <= previous {
					return protocol.ReportPage{}, protocol.Fail("INTERNAL_ERROR", "完整日志的脱敏尾段未前进")
				}
			}
			if truncated {
				break
			}
			if !page.HasMore {
				if page.Log != nil {
					appendText(fmt.Sprintf("\n日志状态：%s；已保存序号：%d；缺口起点：%d。\n", page.Log.State, page.Log.CommittedSeq, page.Log.MissingFrom))
				}
				if delivered < stream.Last {
					appendText("\n未完成行或分片尚未通过完整脱敏，已省略。\n")
				}
				break
			}
			if page.NextAfter <= after {
				return protocol.ReportPage{}, protocol.Fail("STORAGE_UNAVAILABLE", "导出日志分页未前进")
			}
			after = page.NextAfter
		}
		if truncated {
			break
		}
	}
	if truncated {
		out.WriteString("\n> 排障包达到输入或输出上限，后续内容已截断。\n")
	}
	if modelPartial {
		out.WriteString("\n> 模型检测超时：已保留完成的识别，剩余内容仅经过规则检测。\n")
	}
	if _, err = c.reportJobs(ctx, p.JobIDs, p.WorkspaceID, gui); err != nil {
		return protocol.ReportPage{}, err
	}
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	if protection != c.secrets.guard.Load() || c.privacyState.privacy.Revision != config.Revision || c.privacyState.privacyEpoch != epoch {
		return protocol.ReportPage{}, protocol.Fail("REDACTION_CONFIG_CHANGED", "生成期间隐私配置已变化，请重新导出")
	}
	id := protocol.ID("report")
	r := &reportExport{protection: protection, text: out.String(), mode: config.Mode, jobs: slices.Clone(p.JobIDs), workspace: p.WorkspaceID, revision: config.Revision, epoch: epoch, expires: time.Now().Add(5 * time.Minute), truncated: truncated, gui: gui}
	r.modelPartial = modelPartial
	c.reportState.add(id, r)
	if !gui {
		for host, report := range reports {
			c.stagePrivacy(ctx, privacyDelivery{host: host, channel: "report", id: host, revision: config.Revision, epoch: epoch, report: report, contextText: r.text})
		}
	}
	return reportPage(id, r, 0), nil
}

// Indent every untrusted line: terminal escape sequences and Markdown/HTML in
// remote output must not turn into executable markup in an exported report.
func reportText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
	return "    " + strings.ReplaceAll(s, "\n", "\n    ") + "\n"
}
func reportPage(id string, r *reportExport, after int) protocol.ReportPage {
	end := min(len(r.text), after+reportPageBytes)
	for end < len(r.text) && !utf8.RuneStart(r.text[end]) {
		end--
	}
	return protocol.ReportPage{ID: id, Mode: r.mode, Text: r.text[after:end], NextAfter: end, HasMore: end < len(r.text), Truncated: r.truncated, Redacted: true, PrivacyRevision: r.revision, PrivacyEpoch: r.epoch, ModelPartial: r.modelPartial}
}
func (c *Core) ReportRead(ctx context.Context, p protocol.ReportParams, gui bool) (protocol.ReportPage, error) {
	r := c.reportState.get(p.ID)
	if r == nil || time.Now().After(r.expires) || r.gui != gui {
		return protocol.ReportPage{}, protocol.Fail("NOT_FOUND", "排障包不存在或已过期")
	}
	if p.After < 0 || p.After > len(r.text) || p.After < len(r.text) && !utf8.RuneStart(r.text[p.After]) {
		return protocol.ReportPage{}, protocol.Fail("INVALID_ARGUMENT", "排障包游标无效")
	}
	if _, err := c.reportJobs(ctx, r.jobs, r.workspace, gui); err != nil {
		return protocol.ReportPage{}, err
	}
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	if r.protection != c.secrets.guard.Load() || c.privacyState.privacy.Revision != r.revision || c.privacyState.privacyEpoch != r.epoch {
		return protocol.ReportPage{}, protocol.Fail("REDACTION_CONFIG_CHANGED", "隐私配置已变化，请重新导出")
	}
	return reportPage(p.ID, r, p.After), nil
}
func (c *Core) ReportClose(id string, gui bool) { c.reportState.close(id, gui) }

func (s *reportRuntime) begin() error {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	for id, r := range s.reports {
		if time.Now().After(r.expires) {
			delete(s.reports, id)
		}
	}
	if s.reportBuilding || len(s.reports) >= 2 {
		return protocol.Fail("RESOURCE_BUSY", "排障包生成或保留数量已达上限，请先关闭已有导出")
	}
	s.reportBuilding = true
	return nil
}
func (s *reportRuntime) finish() { s.reportMu.Lock(); s.reportBuilding = false; s.reportMu.Unlock() }
func (s *reportRuntime) add(id string, r *reportExport) {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	if s.reports == nil {
		s.reports = map[string]*reportExport{}
	}
	s.reports[id] = r
}
func (s *reportRuntime) get(id string) *reportExport {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	return s.reports[id]
}
func (s *reportRuntime) close(id string, gui bool) {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	if r := s.reports[id]; r != nil && r.gui == gui {
		delete(s.reports, id)
	}
}
