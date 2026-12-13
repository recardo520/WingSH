// Package risk annotates scripts. It never grants execution authority.
package risk

import (
	"mvdan.cc/sh/v3/syntax"
	"path"
	"wingsh/internal/protocol"
	"strings"
)

func Analyze(script, interpreter string) []protocol.RiskFinding {
	findings := []protocol.RiskFinding{}
	if script == "" {
		return findings
	}
	name := path.Base(interpreter)
	if name != "sh" && name != "bash" && name != "dash" {
		return []protocol.RiskFinding{{Level: "unknown", Line: 1, Column: 1, Message: "此解释器不在 shell 风险解析范围，须人工审阅"}}
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return []protocol.RiskFinding{{Level: "unknown", Line: 1, Column: 1, Message: "脚本无法完整解析，须人工审阅；解析结果不提供只读保证"}}
	}
	add := func(n syntax.Node, level, message string) {
		if len(findings) >= 128 {
			return
		}
		p := n.Pos()
		findings = append(findings, protocol.RiskFinding{Level: level, Line: p.Line(), Column: p.Col(), Message: message})
	}
	syntax.Walk(file, func(n syntax.Node) bool {
		if len(findings) >= 128 {
			return false
		}
		switch node := n.(type) {
		case *syntax.Redirect:
			if node.Op == syntax.RdrOut || node.Op == syntax.AppOut || node.Op == syntax.ClbOut || node.Op == syntax.RdrInOut || node.Op == syntax.RdrAll || node.Op == syntax.AppAll {
				add(node, "change", "文件重定向可能创建或修改文件")
			}
			if node.Word != nil && (strings.Contains(node.Word.Lit(), "sshd_config") || strings.Contains(node.Word.Lit(), "authorized_keys")) {
				add(node, "high", "重定向涉及 SSH 访问控制文件")
			}
		case *syntax.ProcSubst:
			add(node, "unknown", "进程替换包含额外执行，须检查嵌套命令")
		case *syntax.CmdSubst:
			add(node, "unknown", "命令替换包含额外执行，须检查嵌套命令")
		case *syntax.CallExpr:
			if len(node.Args) == 0 {
				return true
			}
			literal := node.Args[0].Lit()
			if literal == "" {
				add(node, "unknown", "动态命令名称无法静态判定")
				return true
			}
			cmd := path.Base(literal)
			switch cmd {
			case "rm", "rmdir", "shred", "mkfs", "dd", "reboot", "shutdown", "iptables", "nft", "ufw", "chmod", "chown", "sudo", "su":
				add(node, "high", "删除、权限、提权或系统变更命令："+cmd)
			case "systemctl", "service", "launchctl", "docker", "podman", "kubectl", "tee", "sed", "mv", "cp", "install", "touch", "truncate":
				add(node, "change", "此工具可能改变系统、容器或文件状态："+cmd)
			case "eval", "source", ".", "sh", "bash", "python", "python3", "node", "perl", "ruby", "mysql", "psql", "sqlite3":
				add(node, "unknown", "动态执行、嵌入语言或数据库内容需要额外审阅："+cmd)
			}
			for _, arg := range node.Args {
				v := arg.Lit()
				if strings.Contains(v, "sshd_config") || strings.Contains(v, "authorized_keys") {
					add(arg, "high", "涉及 SSH 访问控制文件")
				}
			}
		}
		return true
	})
	if len(findings) == 128 {
		findings = append(findings, protocol.RiskFinding{Level: "unknown", Line: 1, Column: 1, Message: "风险提示超过 128 项，已截断；请完整审阅脚本"})
	}
	if len(findings) == 0 {
		findings = append(findings, protocol.RiskFinding{Level: "unknown", Line: 1, Column: 1, Message: "未发现已知风险模式；这不代表脚本只读或安全"})
	}
	return findings
}
