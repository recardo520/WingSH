package core

import (
	"slices"
	"sort"

	"wingsh/internal/protocol"
)

func normalizeInspectAllow(in []string) ([]string, error) {
	out := slices.Clone(in)
	for _, kind := range out {
		if !slices.Contains(protocol.InspectKinds, kind) {
			return nil, protocol.Fail("INVALID_ARGUMENT", "巡检授权包含未知能力")
		}
	}
	sort.Strings(out)
	return slices.Compact(out), nil
}
func normalizeInspectionStart(p *protocol.StartParams) error {
	if p.Inspection != nil && p.FileApply != nil {
		return protocol.Fail("INVALID_ARGUMENT", "不能混合多种任务类型")
	}
	if p.Inspection == nil {
		return nil
	}
	s, err := protocol.NormalizeInspect(*p.Inspection)
	if err != nil {
		return err
	}
	script, err := protocol.InspectScript(s)
	if err != nil {
		return err
	}
	if p.Mode != "" && p.Mode != "exec" || p.Cwd != "" || len(p.Env) != 0 || p.Interpreter != "" && p.Interpreter != "/bin/sh" || p.Script != "" && p.Script != script {
		return protocol.Fail("INVALID_ARGUMENT", "结构化巡检不接受自定义脚本、环境、目录或解释器")
	}
	p.Inspection = &s
	p.Script = script
	p.Interpreter = "/bin/sh"
	if p.RunTimeoutMS == 0 {
		p.RunTimeoutMS = 15000
	}
	if p.RunTimeoutMS > 30000 {
		return protocol.Fail("INVALID_ARGUMENT", "巡检运行时间最多 30 秒")
	}
	return nil
}
func inspectionGrantAllows(g ApprovalGrant, s *protocol.InspectSpec) bool {
	return len(g.Capabilities) == 0 || s != nil && slices.Contains(g.Capabilities, s.Kind)
}

func inspectAutoAllowed(h protocol.Host, kind string) bool {
	switch h.Policy {
	case "auto":
		return true
	case "confirm":
		return slices.Contains(h.InspectAllow, kind)
	default:
		return false
	}
}
