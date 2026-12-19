// Package sshconfig parses a conservative configuration subset without invoking
// ssh -G, a shell, Match exec, ProxyCommand, LocalCommand, or an agent signer.
package sshconfig

import (
	"bufio"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

type Candidate struct {
	ProxyCommand  string   `json:"-"`
	HasProxy      bool     `json:"has_proxy,omitempty"`
	RouteLine     int      `json:"route_line,omitempty"`
	Alias         string   `json:"alias"`
	Address       string   `json:"address"`
	Port          int      `json:"port"`
	User          string   `json:"user"`
	IdentityFile  string   `json:"identity_file,omitempty"`
	IdentityAgent string   `json:"identity_agent,omitempty"`
	Jump          string   `json:"jump,omitempty"`
	Warnings      []string `json:"warnings"`
	Supported     bool     `json:"supported"`
}
type route struct {
	kind, value string
	line        int
}
type block struct {
	routes      []route
	patterns    []string
	options     map[string]string
	unsupported []string
}

func words(line string) ([]string, error) {
	// Use the same escape rules for route selection and execution. Otherwise
	// a Windows path can lose separators and be mistaken for "none".
	return tokenize(line, true, runtime.GOOS == "windows")
}

func tokenize(line string, directive, windowsPaths bool) ([]string, error) {
	var out []string
	var b strings.Builder
	var quote rune
	escaped := false
	present := false
	flush := func() {
		if present {
			out = append(out, b.String())
			b.Reset()
			present = false
		}
	}
	for _, r := range line {
		if escaped {
			// In Windows proxy templates a single backslash normally separates
			// path components. Keep escapes for delimiters and doubled slashes.
			if windowsPaths && (!directive || len(out) > 0 && strings.EqualFold(out[0], "proxycommand")) && !strings.ContainsRune("\\\"' \t#", r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
			present = true
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				b.WriteRune(r)
			}
			present = true
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			present = true
			continue
		}
		if r == '#' {
			break
		}
		if r == ' ' || r == '\t' || (directive && r == '=' && (len(out) == 0 || len(out) == 1 && !present)) {
			flush()
		} else {
			b.WriteRune(r)
			present = true
		}
	}
	if quote != 0 || escaped {
		return nil, fmt.Errorf("unclosed quotation or escape")
	}
	flush()
	return out, nil
}
func matches(patterns []string, alias string) bool {
	positive := false
	for _, v := range patterns {
		neg := strings.HasPrefix(v, "!")
		v = strings.TrimPrefix(v, "!")
		ok, e := path.Match(strings.ToLower(v), strings.ToLower(alias))
		if e != nil {
			continue
		}
		if ok && neg {
			return false
		}
		if ok {
			positive = true
		}
	}
	return positive
}
func Parse(text, home, defaultUser string) ([]Candidate, error) {
	if len(text) > 1<<20 {
		return nil, fmt.Errorf("SSH config exceeds 1 MiB")
	}
	blocks := []block{{patterns: []string{"*"}, options: map[string]string{}}}
	aliases := map[string]bool{}
	hasMatch := false
	scanner := bufio.NewScanner(strings.NewReader(text))
	scanner.Buffer(make([]byte, 4096), 64<<10)
	line := 0
	for scanner.Scan() {
		line++
		fields, e := words(scanner.Text())
		if e != nil {
			return nil, fmt.Errorf("line %d: %w", line, e)
		}
		if len(fields) == 0 {
			continue
		}
		key := strings.ToLower(fields[0])
		args := fields[1:]
		if key == "include" {
			return nil, fmt.Errorf("line %d: %s requires manual review; this importer does not execute or expand it", line, key)
		}
		if key == "match" {
			hasMatch = true
			// Match predicates cannot be faithfully evaluated without OpenSSH.
			// Block all affected imports rather than attaching options to a prior Host.
			blocks = append(blocks, block{patterns: []string{"*"}, options: map[string]string{}, unsupported: []string{"match 条件配置不支持，请手动配置"}})
			continue
		}
		if key == "host" {
			if len(args) == 0 {
				return nil, fmt.Errorf("line %d: missing Host patterns", line)
			}
			blocks = append(blocks, block{patterns: args, options: map[string]string{}})
			for _, alias := range args {
				if !strings.ContainsAny(alias, "*?![]") {
					aliases[alias] = true
				}
			}
			continue
		}
		b := &blocks[len(blocks)-1]
		switch key {
		case "proxyjump", "proxycommand":
			if len(args) == 0 || key == "proxyjump" && len(args) != 1 {
				return nil, fmt.Errorf("line %d: invalid proxy directive", line)
			}
			value := args[0]
			if key == "proxycommand" {
				raw := strings.TrimSpace(scanner.Text())
				if len(raw) < len(key) || !strings.EqualFold(raw[:len(key)], key) {
					return nil, fmt.Errorf("line %d: invalid proxy directive", line)
				}
				value = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw[len(key):]), "="))
			}
			if len(args) == 1 && strings.EqualFold(args[0], "none") {
				value = ""
			} else if args[0] == "" {
				return nil, fmt.Errorf("line %d: empty proxy directive", line)
			}
			b.routes = append(b.routes, route{key, value, line})
		case "proxyusefdpass":
			if len(args) != 1 || !strings.EqualFold(args[0], "no") {
				b.unsupported = append(b.unsupported, "不支持的关键配置 ProxyUseFdpass")
			}
		case "hostname", "user", "port", "identityfile", "identityagent":
			if len(args) != 1 {
				return nil, fmt.Errorf("line %d: %s expects one value", line, key)
			}
			if _, ok := b.options[key]; !ok {
				b.options[key] = args[0]
			} else if key == "identityfile" && normalizeIdentity(b.options[key], home) != normalizeIdentity(args[0], home) {
				b.unsupported = append(b.unsupported, "多 IdentityFile 不能自动选择，请手动配置")
			}
		case "localcommand", "remotecommand", "permitlocalcommand", "certificatefile":
			b.unsupported = append(b.unsupported, key+" 不执行或导入")
		case "usekeychain", "addkeystoagent", "identitiesonly", "forwardagent", "forwardx11":
			// These settings do not grant forwarding/signing authority here.
			// WingSH manages credential and agent consent itself and pins identities.
			compatible := len(args) == 1
			value := ""
			if compatible {
				value = strings.ToLower(args[0])
			}
			switch key {
			case "forwardagent", "forwardx11":
				compatible = compatible && value == "no"
			case "addkeystoagent":
				compatible = compatible && (value == "yes" || value == "no" || value == "ask" || value == "confirm")
			default:
				compatible = compatible && (value == "yes" || value == "no")
			}
			if compatible {
				b.unsupported = append(b.unsupported, key+" 未导入，使用 WingSH 自身的凭据管理、固定身份与禁用转发策略")
			} else {
				b.unsupported = append(b.unsupported, "不支持的关键配置 "+key+"；请手动确认认证与转发语义")
			}
		case "compression", "serveraliveinterval", "serveralivecountmax", "tcpkeepalive", "loglevel", "connecttimeout", "connectionattempts", "controlmaster", "controlpath", "controlpersist", "hashknownhosts", "visualhostkey", "batchmode":
			b.unsupported = append(b.unsupported, key+" 未导入，使用 WingSH 自身设置")
		default:
			b.unsupported = append(b.unsupported, "不支持的关键配置 "+key+"；请手动确认目标、认证与信任语义")
		}
	}
	if e := scanner.Err(); e != nil {
		return nil, e
	}
	if len(aliases) > 200 {
		return nil, fmt.Errorf("at most 200 literal Host aliases supported")
	}
	if hasMatch && len(aliases) == 0 {
		return nil, fmt.Errorf("Match conditions require manual configuration")
	}
	names := make([]string, 0, len(aliases))
	for a := range aliases {
		names = append(names, a)
	}
	sort.Strings(names)
	result := []Candidate{}
	for _, alias := range names {
		c := Candidate{Alias: alias, Address: alias, Port: 22, User: defaultUser, Supported: true, Warnings: []string{}}
		opts := map[string]string{}
		identityFiles := map[string]bool{}
		for _, b := range blocks {
			if !matches(b.patterns, alias) {
				continue
			}
			for _, r := range b.routes {
				if c.RouteLine != 0 {
					if len(c.Warnings) < 64 {
						c.Warnings = append(c.Warnings, fmt.Sprintf("第 %d 行 %s 已忽略，使用第 %d 行的连接方式", r.line, r.kind, c.RouteLine))
					}
					continue
				}
				c.RouteLine = r.line
				if r.kind == "proxyjump" {
					c.Jump = r.value
				} else {
					c.ProxyCommand = r.value
					c.HasProxy = r.value != ""
				}
			}
			if b.options["identityfile"] != "" {
				identityFiles[normalizeIdentity(b.options["identityfile"], home)] = true
			}
			for k, v := range b.options {
				if _, ok := opts[k]; !ok {
					opts[k] = v
				}
			}
			for _, w := range b.unsupported {
				c.Warnings = append(c.Warnings, w)
				if strings.HasPrefix(w, "localcommand ") || strings.HasPrefix(w, "remotecommand ") || strings.HasPrefix(w, "certificatefile ") || strings.HasPrefix(w, "permitlocalcommand ") || strings.HasPrefix(w, "多 IdentityFile") || strings.HasPrefix(w, "match ") || strings.HasPrefix(w, "不支持的关键配置 ") {
					c.Supported = false
				}
			}
		}
		if len(identityFiles) > 1 {
			c.Supported = false
			c.Warnings = append(c.Warnings, "多 IdentityFile 跨配置块累加，不能自动选择，请手动配置")
		}
		if v := opts["hostname"]; v != "" {
			c.Address = v
		}
		if v := opts["user"]; v != "" {
			c.User = v
		}
		if v := opts["port"]; v != "" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 65535 {
				c.Supported = false
				c.Warnings = append(c.Warnings, "Port 无效")
			} else {
				c.Port = n
			}
		}
		expand := func(v string) string {
			if strings.HasPrefix(v, "~/") {
				v = filepath.Join(home, v[2:])
			}
			if strings.ContainsAny(v, "%$") {
				c.Supported = false
				c.Warnings = append(c.Warnings, "含未支持的配置变量："+v)
			}
			return v
		}
		c.IdentityFile = expand(opts["identityfile"])
		c.IdentityAgent = expand(opts["identityagent"])
		if strings.EqualFold(c.IdentityAgent, "none") {
			c.IdentityAgent = ""
		}
		if c.IdentityFile != "" && !filepath.IsAbs(c.IdentityFile) {
			c.Supported = false
			c.Warnings = append(c.Warnings, "IdentityFile 必须为绝对路径")
		}
		if c.IdentityAgent != "" && !filepath.IsAbs(c.IdentityAgent) {
			c.Supported = false
			c.Warnings = append(c.Warnings, "IdentityAgent 必须为绝对路径")
		}
		if c.HasProxy {
			if _, err := ProxyArgs(c.ProxyCommand, c.Address, c.Port, c.User, c.Alias); err != nil {
				c.Supported = false
				c.Warnings = append(c.Warnings, err.Error())
			}
		}
		if strings.ContainsAny(c.Jump, ",:@ /\\") {
			c.Supported = false
			c.Warnings = append(c.Warnings, "ProxyJump 仅支持一个已配置的 Host 别名")
		}
		if strings.ContainsAny(c.Address, "%$\x00\r\n") {
			c.Supported = false
			c.Warnings = append(c.Warnings, "HostName 含未支持的变量或控制字符")
		}
		result = append(result, c)
	}
	return result, nil
}

func normalizeIdentity(v, home string) string {
	if strings.HasPrefix(v, "~/") {
		v = filepath.Join(home, v[2:])
	}
	return filepath.Clean(v)
}
