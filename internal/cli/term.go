package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

func (c *cli) termCommand(fs *flag.FlagSet, command string) func([]string) error {
	var id, lease, connection, host, line, text, key, file string
	var stdin, noWait, noUse, wait, history, readOnly bool
	cols, rows := 100, 30
	idle, timeout := 300*time.Millisecond, 10*time.Second
	if command == "term attach" {
		timeout = 120 * time.Second
	}
	switch command {
	case "term open":
		fs.StringVar(&connection, "connection", "", "连接 ID")
		fs.IntVar(&cols, "cols", cols, "列数 2–400")
		fs.IntVar(&rows, "rows", rows, "行数 2–200")
		fs.BoolVar(&noUse, "no-use", false, "不设为默认终端")
	case "term attach":
		fs.StringVar(&id, "id", "", "终端 ID")
		fs.BoolVar(&readOnly, "read-only", false, "仅选择读取目标，不请求输入控制权")
		fs.DurationVar(&timeout, "timeout", timeout, "等待确认最长超时 1ms–120s")
		fs.BoolVar(&noUse, "no-use", false, "不设为默认终端")
	case "term send", "term screen", "term close":
		fs.StringVar(&id, "id", "", "终端 ID")
		if command != "term close" {
			fs.DurationVar(&idle, "idle", idle, "静默窗口 0–5s")
			fs.DurationVar(&timeout, "timeout", timeout, "最长等待 1ms–120s")
		}
		if command == "term send" {
			fs.StringVar(&lease, "input-lease", "", "显式输入租约")
			fs.StringVar(&line, "line", "", "文本后追加回车")
			fs.StringVar(&text, "text", "", "原样文本")
			fs.StringVar(&key, "key", "", "按键名称")
			fs.StringVar(&file, "file", "", "原始字节文件，- 表示 stdin")
			fs.BoolVar(&stdin, "stdin", false, "从 stdin 读取精确字节")
			fs.BoolVar(&noWait, "no-wait", false, "不等待输出静默")
		} else if command == "term screen" {
			fs.BoolVar(&wait, "wait", false, "等待输出静默")
		}
	case "term ls":
		fs.BoolVar(&history, "history", false, "包含可读取的历史终端；历史只允许 screen 读取")
		fs.StringVar(&host, "host", "", "主机名或 ID")
	}
	return func(args []string) error {
		if command == "term open" {
			if len(args) > 1 || len(args) == 1 && strings.TrimSpace(args[0]) == "" {
				return invalid("term open 最多接受一个主机")
			}
			if cols < 2 || cols > 400 || rows < 2 || rows > 200 {
				return invalid("终端尺寸范围为 2–400 列、2–200 行")
			}
			target := ""
			if len(args) == 1 {
				target = args[0]
			}
			conn, err := c.selectConnection(target, connection, connectionOptions{explicit: present(fs, "connection"), requireReady: true, method: "terminals.open"})
			if err != nil {
				return err
			}
			var terminal protocol.TerminalView
			if err = c.call("terminals.open", protocol.TerminalParams{ConnectionID: conn.ID, ConnectRequestID: conn.ConnectRequestID, Columns: cols, Rows: rows}, &terminal, 10*time.Second); err != nil {
				return err
			}
			if terminal.ID == "" || terminal.HostID != "" && terminal.HostID != conn.HostID || terminal.ConnectionID != "" && terminal.ConnectionID != conn.ID {
				return protocol.Fail("PROTOCOL_MISMATCH", "新终端与指定连接不一致")
			}
			c.terminalID = terminal.ID
			fmt.Fprintln(c.errOut, "terminal_id="+terminal.ID)
			if terminal.Number > 0 {
				fmt.Fprintf(c.errOut, "terminal_number=#%d\n", terminal.Number)
			}
			if !noUse {
				if err = c.saveSession(sessionContext{Host: terminal.HostID, Connection: terminal.ConnectionID, Terminal: terminal.ID, InputLease: terminal.InputLease, WriteEpoch: terminal.WriteEpoch}); err != nil {
					return fmt.Errorf("终端 %s 已创建，但保存会话失败: %w", terminal.ID, err)
				}
			}
			return c.readScreen(terminal.ID, true, idle, timeout)
		}
		if command == "term attach" {
			return c.attachTerminal(args, id, present(fs, "id"), readOnly, noUse, timeout)
		}
		if command == "term use" {
			if len(args) != 2 || args[0] == "" || args[1] == "" {
				return invalid("term use 需要终端 ID 和显式租约")
			}
			var snap protocol.TerminalRead
			if err := c.checkTerminalScope(args[0]); err != nil {
				return err
			}
			if err := c.call("terminals.read", protocol.TerminalParams{ID: args[0], Format: "screen"}, &snap, 10*time.Second); err != nil {
				return err
			}
			t := snap.Terminal
			if t.ID != args[0] {
				return protocol.Fail("PROTOCOL_MISMATCH", "终端回执与指定 ID 不一致")
			}
			if t.State != "ready" || t.InputOwner != "ai" || t.InputLease != args[1] {
				return protocol.Fail("INPUT_OWNER_MISMATCH", "终端未就绪或租约已失效，请在桌面重新移交 AI 输入")
			}
			if err := c.saveSession(sessionContext{Host: t.HostID, Connection: t.ConnectionID, Terminal: t.ID, InputLease: args[1], WriteEpoch: t.WriteEpoch}); err != nil {
				return err
			}
			return c.emit(t, func() error { _, err := fmt.Fprintln(c.out, "当前终端 "+t.ID); return err })
		}
		if len(args) != 0 {
			return invalid(command + " 不接受位置参数")
		}
		if command == "term ls" {
			host, err := c.hostFilter(host, present(fs, "host"))
			if err != nil {
				return err
			}
			archive := ""
			if history {
				archive = "all"
			}
			items, err := listAll[protocol.TerminalView](c, "terminals.list", protocol.ListParams{HostID: host, WorkspaceID: c.workspaceID(), Archive: archive})
			if err != nil {
				return err
			}
			filtered := []protocol.TerminalView{}
			for _, t := range items {
				if c.hostInScope(t.HostID) {
					filtered = append(filtered, publicTerminal(t))
				}
			}
			sort.Slice(filtered, func(i, j int) bool {
				if filtered[i].HostID != filtered[j].HostID {
					return filtered[i].HostID < filtered[j].HostID
				}
				if filtered[i].Number != filtered[j].Number {
					return filtered[i].Number < filtered[j].Number
				}
				return filtered[i].ID < filtered[j].ID
			})
			return c.emit(filtered, func() error { return c.terminalRows(filtered) })
		}
		if (command == "term send" && noWait || command == "term screen" && !wait) && (present(fs, "idle") || present(fs, "timeout")) {
			return invalid("--idle 和 --timeout 仅在等待屏幕时有效")
		}
		var data []byte
		var err error
		if _, err = durationMS(timeout, 2*time.Minute); err != nil {
			return err
		}
		if idle < 0 || idle > 5*time.Second || idle > 0 && idle < time.Millisecond {
			return invalid("静默窗口必须为 0 或 1ms–5s")
		}
		if command == "term send" {
			count := 0
			for _, name := range []string{"line", "text", "key", "file"} {
				if present(fs, name) {
					count++
				}
			}
			if stdin {
				count++
			}
			if count != 1 {
				return invalid("--line/--text/--key/--stdin/--file 必须且只能提供一个")
			}

			switch {
			case present(fs, "line"):
				data = []byte(line + "\r")
			case present(fs, "text"):
				data = []byte(text)
			case present(fs, "key"):
				value, ok := terminalKeys[key]
				if !ok {
					return invalid("不支持的按键: " + key)
				}
				data = []byte(value)
			default:
				if stdin {
					file = "-"
				}
				data, err = c.readFile(file, 64<<10)
				if err != nil {
					return err
				}
			}
			if err = nonemptyInput(data); err != nil {
				return err
			}
			if len(data) > 64<<10 {
				return invalid("终端输入最多 64 KiB（含追加回车）")
			}
		}
		s, err := c.terminalContext(id, present(fs, "id"), lease, present(fs, "input-lease"))
		if err != nil {
			return err
		}
		if command == "term close" {
			if err = c.checkTerminalScope(s.Terminal); err != nil {
				return err
			}
			var terminal protocol.TerminalView
			if err = c.call("terminals.close", protocol.TerminalParams{ID: s.Terminal}, &terminal, 10*time.Second); err != nil {
				return err
			}
			saved, err := c.loadSession()
			if err != nil {
				return err
			}
			if saved.Terminal == s.Terminal {
				if err = c.saveSession(sessionContext{}); err != nil {
					return err
				}
			}
			return c.emit(terminal, func() error { _, err := fmt.Fprintf(c.out, "%s %s\n", terminal.ID, terminal.State); return err })
		}
		if command == "term send" {
			if err = c.ensureWorkspace(); err != nil {
				return err
			}
			c.terminalID = s.Terminal
			if c.sessionToken != "" && (s.WriteEpoch != 0 || s.InputLease == "") {
				// The session lookup already checks the project and the private binding.
				// A revoked terminal need not be visible in the history list at all.
				var current protocol.TerminalView
				if err = c.call("terminals.session", protocol.TerminalParams{ID: s.Terminal, WorkspaceID: c.workspaceID()}, &current, 10*time.Second); err != nil {
					var failure *protocol.Error
					if s.InputLease != "" && errors.As(err, &failure) && (failure.Code == "PERMISSION_DENIED" || failure.Code == "NOT_FOUND") {
						if clearErr := c.clearLease(s.Terminal, s.InputLease); clearErr != nil {
							return fmt.Errorf("清除失效租约失败: %w", clearErr)
						}
						return protocol.Fail("INPUT_OWNER_MISMATCH", "原终端不再授权此会话；请在桌面确认控制权，勿重发旧输入")
					}
					return err
				}
				if current.ID != s.Terminal {
					return protocol.Fail("PROTOCOL_MISMATCH", "终端状态与指定目标不一致")
				}
				if err = c.checkHostScope(current.HostID); err != nil {
					return err
				}
				if current.WriteEpoch != s.WriteEpoch {
					if current.AIAuthorized && !current.ReadAllowed && current.InputOwner == "ai" {
						s.Host, s.Connection, s.InputLease, s.WriteEpoch = current.HostID, current.ConnectionID, current.InputLease, current.WriteEpoch
						if err = c.saveSession(s); err != nil {
							return err
						}
						return protocol.Fail("TERMINAL_STATE_CHANGED", "此终端仅授权写入，已刷新控制状态；本次输入未发送，请确认下一项新操作。需要查看屏幕请在桌面授予读取权")
					}
					return protocol.Fail("TERMINAL_STATE_CHANGED", "人工交接后请先 term screen 读取新状态；不要重发先前输入")
				}
				if (present(fs, "input-lease") || os.Getenv("WINGSH_INPUT_LEASE") != "") && current.InputLease != s.InputLease {
					return protocol.Fail("INPUT_OWNER_MISMATCH", "指定的输入租约与当前终端不一致；请先确认控制权")
				}
				s.InputLease = current.InputLease
			} else if err = c.checkTerminalScope(s.Terminal); err != nil {
				return err
			}
			if s.InputLease == "" {
				return protocol.Fail("INPUT_OWNER_MISMATCH", "此终端正在人工处理或尚未授权给当前 AI；请在桌面交接后 term screen 继续")
			}
			// Core checks the live grant and input epoch atomically at dispatch.
			var written protocol.TerminalWriteResult
			err = c.call("terminals.write", protocol.TerminalParams{ID: s.Terminal, InputLease: s.InputLease, WriteEpoch: s.WriteEpoch, Data: data}, &written, 10*time.Second)
			if err != nil {
				var failure *protocol.Error
				if errors.As(err, &failure) && failure.Code == "INPUT_OWNER_MISMATCH" {
					if clearErr := c.clearLease(s.Terminal, s.InputLease); clearErr != nil {
						fmt.Fprintln(c.errOut, "清除失效租约失败: "+clearErr.Error())
					}
					fmt.Fprintln(c.errOut, "终端控制权已变化；请等待桌面交还后 term screen 读取状态，勿重发旧输入")
				}
				if failure != nil && failure.Details["input_may_have_been_sent"] == true {
					fmt.Fprintln(c.errOut, "输入可能已部分送达；请先用 term screen 查看，勿盲目重发")
				}
				return err
			}
			c.inputReceipt = &written
			if written.BufferedBytes > 0 || written.DiscardedBytes > 0 {
				fmt.Fprintf(c.errOut, "terminal input: written_bytes=%d buffered_bytes=%d discarded_bytes=%d；已写入部分勿重发\n", written.WrittenBytes, written.BufferedBytes, written.DiscardedBytes)
			}
			if written.Status == "buffered" {
				return c.emit(written, func() error { return nil })
			}
			// A partial alias leaves the command unfinished. A no-echo PTY
			// cannot produce the expected response until the suffix arrives.
			wait = !noWait && written.Status != "partial_buffered"
		}
		if command == "term screen" {
			c.rememberTerminal = true
			if err = c.checkTerminalScope(s.Terminal); err != nil {
				return err
			}
		}
		err = c.readScreenWithInput(s.Terminal, wait, idle, timeout, c.inputReceipt)
		if err != nil && command == "term send" {
			fmt.Fprintln(c.errOut, "输入已发送；请用 term screen 继续读取，不要重新发送输入")
		}
		return err
	}
}
func (c *cli) readScreen(id string, wait bool, idle, timeout time.Duration) error {
	return c.readScreenWithInput(id, wait, idle, timeout, nil)
}
func (c *cli) readScreenWithInput(id string, wait bool, idle, timeout time.Duration, input *protocol.TerminalWriteResult) error {
	return c.readScreenWithMeta(id, wait, idle, timeout, input, "", false)
}
func (c *cli) readScreenWithMeta(id string, wait bool, idle, timeout time.Duration, input *protocol.TerminalWriteResult, grantedMode string, reused bool) error {
	var snap protocol.TerminalRead
	p := protocol.TerminalParams{ID: id, Format: "screen", Wait: wait, IdleMS: idle.Milliseconds(), TimeoutMS: timeout.Milliseconds()}
	if input != nil && wait {
		p.RequireNew = true
		p.After = input.BeforeSeq
	}
	if err := c.call("terminals.read", p, &snap, timeout); err != nil {
		return err
	}
	if snap.Terminal.ID != "" && snap.Terminal.ID != id {
		return protocol.Fail("PROTOCOL_MISMATCH", "屏幕回执与指定终端不一致")
	}
	saved, err := c.loadSession()
	if err != nil {
		return err
	}
	if saved.Terminal == id || c.rememberTerminal {
		saved.Terminal = id
		if snap.Terminal.HostID != "" {
			saved.Host = snap.Terminal.HostID
		}
		if snap.Terminal.ConnectionID != "" {
			saved.Connection = snap.Terminal.ConnectionID
		}
		if grantedMode == "read_only" || snap.Terminal.InputOwner != "ai" {
			saved.InputLease = ""
		} else {
			saved.InputLease = snap.Terminal.InputLease
		}
		saved.WriteEpoch = snap.Terminal.WriteEpoch
		if err = c.saveSession(saved); err != nil {
			return err
		}
	}
	snap.Terminal = publicTerminal(snap.Terminal)
	snap.Input = input
	snap.GrantedMode = grantedMode
	snap.Reused = reused
	snap.Redacted = snap.Redacted || c.redacted
	// ANSI is a desktop field. Only expose it on an explicit, unprotected read.
	type screenView struct {
		*protocol.TerminalScreen
		ANSI string `json:"ansi,omitempty"`
	}
	response := struct {
		protocol.TerminalRead
		State    string        `json:"state"`
		Screen   *screenView   `json:"screen,omitempty"`
		Recovery *recoveryInfo `json:"recovery,omitempty"`
	}{TerminalRead: snap, State: snap.Terminal.State}
	if snap.Screen != nil {
		response.Screen = &screenView{TerminalScreen: snap.Screen}
		if c.ansi && !snap.Redacted {
			response.Screen.ANSI = snap.Screen.ANSI
		}
	}
	if snap.WaitTimedOut {
		response.Recovery = &recoveryInfo{Stage: "terminals.read", Admission: "accepted", TerminalID: id, Next: "read_screen"}
	}
	if err := c.emit(response, func() error { return c.screenText(snap) }); err != nil {
		return err
	}
	if snap.WaitTimedOut {
		fmt.Fprintln(c.errOut, "屏幕等待超时；已显示当前快照，静默不表示命令完成")
		return exit(124)
	}
	if snap.Terminal.State == "closed" && snap.Terminal.Error != nil {
		fmt.Fprintf(c.errOut, "%s: %s\n", snap.Terminal.Error.Code, snap.Terminal.Error.Message)
		return exit(protocol.ExitCode(protocol.Response{Error: snap.Terminal.Error}))
	}
	return nil
}

func parseTerminalNumber(raw string) (int, error) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, invalid("终端编号必须为正整数（如 5 或 #5）")
	}
	return n, nil
}

func (c *cli) attachTerminal(args []string, id string, idExplicit, readOnly, noUse bool, timeout time.Duration) error {
	timeoutMS, err := durationMS(timeout, 2*time.Minute)
	if err != nil {
		return err
	}
	p := protocol.TerminalAttachParams{
		Mode:      "control",
		TimeoutMS: timeoutMS,
	}
	if readOnly {
		p.Mode = "read_only"
	}
	if idExplicit {
		if id == "" {
			return invalid("--id 不能为空")
		}
		if len(args) != 0 {
			return invalid("指定 --id 时不能再传位置参数")
		}
		p.ID = id
		c.terminalID = id
	} else {
		var hostArg, numArg string
		switch len(args) {
		case 1:
			var ok bool
			hostArg, numArg, ok = strings.Cut(args[0], "#")
			if !ok || hostArg == "" || numArg == "" {
				return invalid("term attach 用法：term attach <HOST> <NUMBER> | <HOST>#<NUMBER> | --id <ID>")
			}
		case 2:
			hostArg, numArg = args[0], args[1]
		default:
			return invalid("term attach 用法：term attach <HOST> <NUMBER> | <HOST>#<NUMBER> | --id <ID>")
		}
		if strings.TrimSpace(hostArg) == "" {
			return invalid("主机不能为空")
		}
		n, err := parseTerminalNumber(numArg)
		if err != nil {
			return err
		}
		h, err := c.resolveHost(hostArg)
		if err != nil {
			return err
		}
		p.HostID = h.ID
		p.Number = n
	}
	if err = c.ensureWorkspace(); err != nil {
		return err
	}
	p.WorkspaceID = c.workspaceID()

	parent := c.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	started := false
	for {
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return c.settleTerminalAttach("TERMINAL_ATTACH_EXPIRED", noUse)
			}
			return c.settleTerminalAttach("TERMINAL_ATTACH_CANCELLED", noUse)
		}
		var result protocol.TerminalAttachResult
		if err := c.call("terminals.attach", p, &result, 10*time.Second); err != nil {
			if c.terminalAttachRequest != nil {
				return c.settleTerminalAttach("TERMINAL_ATTACH_CANCELLED", noUse)
			}
			var failure *protocol.Error
			if errors.As(err, &failure) && failure.Code != "CORE_UNAVAILABLE" && failure.Code != "SUBMISSION_UNKNOWN" {
				return err
			}
			return protocol.Fail("TERMINAL_ATTACH_UNKNOWN", "未收到接管结果；不能确认是否已授予控制权。请用同一会话、同一目标重试 attach 查询结果："+err.Error())
		}
		if result.Request != nil && !started {
			p.RequestID = result.Request.RequestID
			p.ResumeToken = result.ResumeToken
			started = true
			if result.Request.State == "pending" && result.Error == nil && result.Terminal == nil {
				if c.terminalID == "" {
					c.terminalID = result.Request.TerminalID
				}
				reqCopy := p
				c.terminalAttachRequest = &reqCopy
				fmt.Fprintf(c.errOut, "wait_for=terminal_approval attach_request_id=%s；等待 WingSH 桌面确认终端 #%d（超时或中断会查询取消结果）\n", p.RequestID, result.Request.TerminalNumber)
			}
		}
		if result.Error != nil {
			c.terminalAttachRequest = nil
			return result.Error
		}
		if result.Terminal != nil {
			c.terminalAttachRequest = nil
			if err = c.acceptTerminalGrant(p, &result, noUse); err != nil {
				return err
			}
			term, granted := result.Terminal, result.GrantedMode
			if term.Number > 0 {
				fmt.Fprintf(c.errOut, "terminal_id=%s number=#%d mode=%s reused=%t\n", term.ID, term.Number, granted, result.Reused)
			} else {
				fmt.Fprintf(c.errOut, "terminal_id=%s mode=%s reused=%t\n", term.ID, granted, result.Reused)
			}
			if granted == "read_only" {
				fmt.Fprintln(c.errOut, "当前仅选择读取目标，未接管输入；需要操作时使用 term attach")
			}
			if c.session == "default" {
				fmt.Fprintln(c.errOut, "session=default（并行运行多个 AI 时请分别指定 --session 或设置 WINGSH_SESSION）")
			}
			if err = c.readScreenWithMeta(term.ID, false, 300*time.Millisecond, 10*time.Second, nil, granted, result.Reused); err != nil {
				return fmt.Errorf("终端 %s 已获 %s 权限，但首屏读取失败；请继续 term screen，不要重新发送输入: %w", term.ID, granted, err)
			}
			return nil
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}

// Both a normal grant and a grant that wins a cancellation race must
// match the requested target before exposing a receipt or saving a lease.
func (c *cli) acceptTerminalGrant(p protocol.TerminalAttachParams, result *protocol.TerminalAttachResult, noUse bool) error {
	t := result.Terminal
	if t.ID == "" || p.ID != "" && t.ID != p.ID || p.HostID != "" && (p.HostID != t.HostID || p.Number != t.Number) {
		return protocol.Fail("PROTOCOL_MISMATCH", "接管回执与指定终端不一致")
	}
	if err := c.checkHostScope(t.HostID); err != nil {
		return err
	}
	if result.GrantedMode == "" {
		result.GrantedMode = "read_only"
		if p.Mode == "control" && t.InputOwner == "ai" && t.InputLease != "" {
			result.GrantedMode = "control"
		}
	}
	if result.GrantedMode != "read_only" && (result.GrantedMode != "control" || p.Mode != "control") {
		return protocol.Fail("PROTOCOL_MISMATCH", "接管回执与请求的权限不一致")
	}
	if result.GrantedMode != "control" || t.InputOwner != "ai" {
		t.InputLease = ""
	}
	c.terminalID, c.attachOutcome = t.ID, result
	if noUse {
		return nil
	}
	if err := c.saveSession(sessionContext{Host: t.HostID, Connection: t.ConnectionID, Terminal: t.ID, InputLease: t.InputLease, WriteEpoch: t.WriteEpoch}); err != nil {
		return fmt.Errorf("终端 %s 已获权限，但保存会话失败: %w", t.ID, err)
	}
	return nil
}

// Cancellation races approval. Return the winning state rather than claiming
// that no grant exists when approval has already committed.
func (c *cli) settleTerminalAttach(code string, noUse bool) error {
	if c.terminalAttachRequest == nil {
		return protocol.Fail("TERMINAL_ATTACH_UNKNOWN", "接管结果未知；请用同一会话、同一目标重试 attach 查询结果")
	}
	cleanup := *c
	cleanup.ctx = context.Background()
	var result protocol.TerminalAttachResult
	pending := *c.terminalAttachRequest
	// Do not repeat settlement from deferred cleanup if the reply is lost:
	// the result is unknown and a second call could silently select a grant.
	c.terminalAttachRequest = nil
	if err := cleanup.call("terminals.cancel_attach", pending, &result, 2*time.Second); err != nil {
		return protocol.Fail("TERMINAL_ATTACH_UNKNOWN", "无法确认接管取消结果；请用同一会话、同一目标重试 attach 查询结果："+err.Error())
	}
	if result.Terminal != nil && result.GrantedMode != "" {
		if err := c.acceptTerminalGrant(pending, &result, noUse); err != nil {
			return err
		}
		t := result.Terminal
		return protocol.Fail("TERMINAL_ATTACH_ALREADY_GRANTED", "桌面批准已先完成，终端 "+t.ID+" 已获 "+result.GrantedMode+" 权限；停止了本次等待，请先 term screen 读取状态再继续")
	}
	if result.Error != nil {
		return result.Error
	}
	if result.Request == nil || result.Request.State == "pending" {
		return protocol.Fail("TERMINAL_ATTACH_UNKNOWN", "核心未确认取消结果；请用同一会话、同一目标重试 attach 查询结果")
	}
	return protocol.Fail(code, "终端接管等待已结束，核心已确认请求为 "+result.Request.State+"；未授予控制权")
}

func (c *cli) cancelPendingTerminalAttach() {
	if c.terminalAttachRequest == nil {
		return
	}
	if err := c.settleTerminalAttach("TERMINAL_ATTACH_CANCELLED", false); err != nil {
		fmt.Fprintln(c.errOut, err)
	}
}
