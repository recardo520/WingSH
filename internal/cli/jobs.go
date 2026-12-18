package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
)

const outputLimit = 256 << 10

var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type jobResult struct {
	Error       *protocol.Error      `json:"error,omitempty"`
	Recovery    *recoveryInfo        `json:"recovery,omitempty"`
	Job         protocol.Job         `json:"job"`
	Output      *protocol.OutputPage `json:"output,omitempty"`
	OutputError *protocol.Error      `json:"output_error,omitempty"`
}

func (c *cli) jobCommand(fs *flag.FlagSet, command string) func([]string) error {
	var connection, host, state, key, file, envFile, cwd, pageToken, interpreter, name string
	var envOptions []string
	var sudoSecret, sudoEnvironment, purpose string
	var stdin, async, wait, raw, cancel bool
	var after uint64
	limit := 50
	waitTimeout, runTimeout := 60*time.Second, 10*time.Minute
	switch command {
	case "run":
		fs.StringVar(&purpose, "provision-purpose", "", "同时申请创建缺失的 sudo 密码，注明用途")
		fs.StringVar(&sudoSecret, "sudo-secret", "", "sudo 认证的项目机密键名")
		fs.StringVar(&sudoEnvironment, "environment", "", "sudo 机密所属环境")
		fs.StringVar(&name, "name", "", "任务名称，最多 100 个字符")
		fs.StringVar(&connection, "connection", "", "连接 ID")
		fs.StringVar(&file, "file", "", "脚本路径，- 表示 stdin")
		fs.BoolVar(&stdin, "stdin", false, "从 stdin 读取脚本")
		fs.StringVar(&interpreter, "interpreter", "/bin/sh", "解释器绝对路径；支持系统 sh/bash/python3，脚本经 stdin 传输，用户读取 stdin 得到 EOF")
		fs.StringVar(&cwd, "cwd", "", "远端绝对目录")
		fs.Var(repeatableFlag(func(value string) error {
			envOptions = append(envOptions, value)
			return nil
		}), "env", "环境变量 KEY=VALUE，可重复；敏感原值请使用 --env-file")
		fs.StringVar(&envFile, "env-file", "", "环境 JSON 对象")
		fs.StringVar(&key, "idempotency-key", "", "提交幂等键，默认自动生成")
		fs.BoolVar(&async, "async", false, "提交后立即返回")
		fs.DurationVar(&waitTimeout, "wait-timeout", waitTimeout, "等待截止时间")
		fs.DurationVar(&runTimeout, "run-timeout", runTimeout, "任务运行超时")
	case "jobs":
		fs.StringVar(&host, "host", "", "主机名或 ID")
		fs.StringVar(&state, "state", "", "任务状态")
		fs.StringVar(&key, "idempotency-key", "", "精确幂等键")
		fs.IntVar(&limit, "limit", 50, "1–200")
		fs.StringVar(&pageToken, "page-token", "", "分页游标")
	case "job":
		fs.BoolVar(&wait, "wait", false, "等待任务终态")
		fs.DurationVar(&waitTimeout, "timeout", waitTimeout, "本次等待超时")
		fs.Uint64Var(&after, "after", 0, "从该事件之后续读")
		fs.BoolVar(&raw, "raw", false, "原始字节；JSON 附带 Base64 data")
		fs.BoolVar(&cancel, "cancel", false, "申请取消")
	}
	return func(args []string) error {
		if command == "jobs" {
			if len(args) != 0 {
				return invalid("jobs 不接受位置参数")
			}
			if limit < 1 || limit > 200 {
				return invalid("limit 必须为 1–200")
			}
			host, err := c.hostFilter(host, present(fs, "host"))
			if err != nil {
				return err
			}
			var page protocol.Page[protocol.Job]
			if err := c.call("jobs.list", protocol.ListParams{WorkspaceID: c.workspaceID(), HostID: host, State: state, IdempotencyKey: key, Limit: limit, PageToken: pageToken}, &page, 10*time.Second); err != nil {
				return err
			}
			// An empty exact lookup is not proof that the operation never ran.
			if c.lookupByKey && len(page.Items) == 0 && page.NextPageToken == "" && pageToken == "" && state == "" {
				recovery := recoveryInfo{Stage: "jobs.list", Admission: "unknown", Key: key, Next: "verify_remote", Manual: true}
				page.Redacted = page.Redacted || c.redacted
				return c.emit(struct {
					protocol.Page[protocol.Job]
					Recovery recoveryInfo `json:"recovery"`
				}{page, recovery}, func() error {
					_, err := fmt.Fprintln(c.errOut, recovery.hint())
					return err
				})
			}
			return c.emit(page, func() error {
				if len(page.Items) == 1 && page.Items[0].AuditWarning != nil {
					fmt.Fprintln(c.errOut, page.Items[0].AuditWarning)
				}
				if err := c.jobRows(page.Items); err != nil {
					return err
				}
				if page.NextPageToken != "" {
					fmt.Fprintln(c.errOut, "next_page_token="+page.NextPageToken)
				}
				return nil
			})
		}
		if _, err := durationMS(waitTimeout, 2*time.Minute); err != nil {
			return err
		}
		var job protocol.Job
		if command == "run" {
			if async && present(fs, "wait-timeout") {
				return invalid("--async 不能与 --wait-timeout 同时使用")
			}
			if (stdin || file == "-") && envFile == "-" {
				return invalid("脚本和 --env-file 不能同时读取 stdin")
			}
			if cwd != "" && (len(cwd) > 64<<10 || !utf8.ValidString(cwd) || strings.ContainsAny(cwd, "\x00\r\n") || !strings.HasPrefix(cwd, "/") && !strings.HasPrefix(cwd, "sx-")) {
				return invalid("--cwd 须为有效的远端绝对路径或隐私代号")
			}
			if len(args) > 0 && (len(args) == 2 || stdin || file != "") && strings.TrimSpace(args[0]) == "" {
				return invalid("主机不能为空")
			}
			var err error
			name, err = protocol.NormalizeJobName(name)
			if err != nil {
				return err
			}
			// A missing script must never execute a host name on a saved target.
			target, script := "", ""
			sourceCount := 0
			if present(fs, "file") {
				sourceCount++
			}
			if stdin {
				sourceCount++
			}
			switch {
			case sudoSecret != "" || sudoEnvironment != "" || purpose != "":
				if len(args) != 4 || strings.TrimSpace(args[0]) == "" || sourceCount != 0 || present(fs, "interpreter") || cwd != "" || len(envOptions) > 0 || envFile != "" {
					return invalid("sudo 仅接受主机、机密引用与独立的 systemctl 命令参数")
				}
				target, script = args[0], strings.Join(args[1:], " ")
				if err := protocol.ValidateSudo(sudoEnvironment, sudoSecret, script); err != nil {
					return err
				}
				sourceCount++
			case sourceCount > 0:
				if len(args) > 1 {
					return invalid("使用 --stdin/--file 时最多提供一个主机")
				}
				if len(args) == 1 {
					target = args[0]
				}
			case len(args) == 2:
				target, script = args[0], args[1]
				sourceCount++
			case len(args) == 1:
				script = args[0]
				sourceCount++
			default:
				return invalid("run 需要脚本；用引号包裹命令，或使用 --stdin/--file")
			}
			if sourceCount != 1 {
				return invalid("脚本文本、--stdin、--file 必须且只能提供一个")
			}
			if target == "" && !(present(fs, "connection") && connection != "") && os.Getenv("WINGSH_HOST") == "" {
				return invalid("run 必须指定主机和脚本；仅显式 --connection 或 WINGSH_HOST 可省略位置主机")
			}
			if _, err := protocol.ExecInterpreterArgs(interpreter); err != nil {
				return invalid(err.Error())
			}
			if runTimeout < time.Millisecond || runTimeout > 24*time.Hour {
				return invalid("运行超时必须为 1ms–24h")
			}
			if stdin {
				file = "-"
			}
			if file != "" {
				data, err := c.readFile(file, protocol.MaxScriptBytes)
				if err != nil {
					return err
				}
				script = string(data)
			}
			if len(script) == 0 || len(script) > protocol.MaxScriptBytes || !utf8.ValidString(script) || strings.ContainsRune(script, 0) {
				return invalid("脚本必须是非空有效 UTF-8，不含 NUL，最多 4 MiB")
			}
			var env map[string]string
			if envFile != "" {
				data, err := c.readFile(envFile, 64<<10)
				if err != nil {
					return err
				}
				var values map[string]any
				if err = json.Unmarshal(data, &values); err != nil || values == nil {
					return invalid("环境必须为 JSON 字符串对象")
				}
				env = make(map[string]string, len(values))
				for k, v := range values {
					value, ok := v.(string)
					if !ok {
						return invalid("环境必须为 JSON 字符串对象")
					}
					env[k] = value
				}
			}
			for _, item := range envOptions {
				k, v, ok := strings.Cut(item, "=")
				if !ok || k == "" {
					return invalid("--env 必须为 KEY=VALUE")
				}
				if env == nil {
					env = map[string]string{}
				}
				if _, exists := env[k]; exists {
					return invalid("重复的环境变量：" + k)
				}
				env[k] = v
			}
			envBytes := 0
			for k, v := range env {
				if !environmentName.MatchString(k) || strings.ContainsRune(v, 0) {
					return invalid("环境变量名称或值无效")
				}
				envBytes += len(k) + len(v) + 1
			}
			if envBytes > 64<<10 {
				return invalid("环境覆盖超过 64 KiB")
			}
			c.operationKey = key
			conn, reused, err := c.priorConnection(key, target, contextValue(connection, present(fs, "connection"), "WINGSH_CONNECTION", ""))
			if err != nil {
				return err
			}
			if key == "" {
				key = protocol.ID("cli")
			}
			c.operationKey = key
			fmt.Fprintln(c.errOut, "idempotency_key="+key)
			if !reused {
				conn, err = c.selectConnection(target, connection, connectionOptions{explicit: present(fs, "connection"), requireReady: true, method: "jobs.start", key: key})
				if err != nil {
					return err
				}
			}
			p := protocol.StartParams{SudoSecret: sudoSecret, SudoEnvironment: sudoEnvironment, Name: name, ConnectionID: conn.ID, ConnectRequestID: conn.ConnectRequestID, Script: script, Mode: "exec", Cwd: cwd, Env: env, IdempotencyKey: key, RunTimeoutMS: runTimeout.Milliseconds()}
			if sudoSecret != "" {
				p.Mode = "sudo"
				p.ProvisionPurpose = purpose
			}
			if present(fs, "interpreter") {
				p.Interpreter = interpreter
			}
			if err = c.call("jobs.start", p, &job, 10*time.Second); err != nil {
				return err
			}
			if !async || c.json {
				fmt.Fprintln(c.errOut, "job_id="+job.ID)
			}
			if async {
				return c.emitJobReceipt(job, func() error { return c.jobMeta(job) })
			}
			wait = true
		} else {
			if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
				return invalid("job 需要一个任务 ID")
			}
			if cancel && (wait || present(fs, "after") || raw || present(fs, "timeout")) {
				return invalid("--cancel 不能与等待或输出选项组合")
			}
			if present(fs, "timeout") && !wait {
				return invalid("--timeout 需要 --wait")
			}
			if err := c.ensureWorkspace(); err != nil {
				return err
			}
			method := "jobs.status"
			if cancel {
				if err := c.checkJobScope(args[0]); err != nil {
					return err
				}
				method = "jobs.cancel"
			}
			if err := c.call(method, protocol.ListParams{ID: args[0], WorkspaceID: c.workspaceID()}, &job, 10*time.Second); err != nil {
				return err
			}
			if err := c.checkHostScope(job.HostID); err != nil {
				return err
			}
			if cancel {
				return c.emitJobReceipt(job, func() error { return c.jobMeta(job) })
			}
		}
		if wait && job.AuditWarning == nil && !job.Terminal() {
			if job.State == "pending_approval" {
				fmt.Fprintf(c.errOut, "wait_for=job_approval 等待桌面审批（最长 %s）…\n", waitTimeout)
			}
			if err := c.call("jobs.wait", protocol.ListParams{ID: job.ID, WorkspaceID: c.workspaceID(), TimeoutMS: waitTimeout.Milliseconds()}, &job, waitTimeout); err != nil {
				return err
			}
		}
		if job.AuditWarning != nil {
			if err := c.emit(jobResult{Job: job, Recovery: c.jobRecovery(job)}, func() error { return c.jobMeta(job) }); err != nil {
				return err
			}
			return exit(70)
		}
		if err := c.showJobUntil(job, after, raw, wait && job.Terminal(), func(result jobResult) error { return c.emit(result, nil) }); err != nil {
			return err
		}
		if job.State == "pending_approval" {
			fmt.Fprintf(c.errOut, "待桌面审批；批准后使用 wingsh job %s --wait\n", job.ID)
			return exit(124)
		}
		if job.WaitTimedOut {
			fmt.Fprintf(c.errOut, "等待超时，任务未被取消；继续: wingsh job %s --wait\n", job.ID)
			return exit(124)
		}
		return exit(jobExitCode(job))
	}
}
func jobExitCode(j protocol.Job) int {
	if j.State == "unknown" {
		return 7
	}
	if j.RemoteExitCode != nil && (j.State == "succeeded" || j.State == "failed") {
		if *j.RemoteExitCode >= 0 && *j.RemoteExitCode <= 255 {
			return *j.RemoteExitCode
		}
		return 1
	}
	if !j.Terminal() {
		return 0
	}
	return protocol.WaitExitCode(j)
}

func (c *cli) showJobUntil(job protocol.Job, after uint64, raw, settle bool, emitJSON func(jobResult) error) error {
	if !c.json {
		if err := c.jobMeta(job); err != nil {
			return err
		}
	}
	parent := c.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, protocol.PrivacyReadTimeout)
	defer cancel()
	reader := *c
	reader.ctx = ctx
	remaining, cursor := outputLimit, after
	var end, prepared uint64
	var combined protocol.OutputPage
	first := true
	finish := func(incomplete bool) error {
		combined.NextAfter = cursor
		if incomplete {
			combined.HasMore = true
		}
		if c.json {
			result := jobResult{Job: job, Output: &combined, Recovery: c.jobRecovery(job)}
			if result.Recovery == nil && combined.HasMore {
				result.Recovery = &recoveryInfo{Stage: "jobs.output", Admission: "accepted", JobID: job.ID, After: &cursor, Next: "read_output"}
			}
			if err := emitJSON(result); err != nil {
				return err
			}
		}
		if incomplete {
			if _, err := fmt.Fprintf(c.errOut, "输出仍在准备，任务未重跑；续读: wingsh job %s --after %d\n", job.ID, cursor); err != nil {
				return err
			}
			return exit(124)
		}
		return nil
	}
	for {
		var page protocol.OutputPage
		readErr := reader.call("jobs.output", protocol.ListParams{ID: job.ID, WorkspaceID: c.workspaceID(), After: cursor, Raw: raw}, &page, 10*time.Second)
		c.redacted = c.redacted || reader.redacted
		// Even the initial job receipt may predate protection being enabled.
		if readErr == nil && (first && page.Redacted && !job.Redacted || !first && combined.Redacted != page.Redacted) {
			readErr = protocol.Fail("REDACTION_CONFIG_CHANGED", "分页期间隐私保护范围变化，请重新读取输出")
		}
		if err := readErr; err != nil {
			var failure *protocol.Error
			if !errors.As(err, &failure) {
				return err
			}
			// A concurrent deadline must not hide an explicit denial.
			if ctx.Err() != nil && failure.Code == "CONNECTION_UNAVAILABLE" {
				return finish(true)
			}
			recovery := outputRecovery(job, failure, cursor)
			// Buffered JSON has not been published. Never resume past bytes
			// discarded because of a privacy, authorization or model failure.
			keep := !first && recovery.Next == "read_output" && failure.Code != "REDACTION_CONFIG_CHANGED"
			if c.json && !keep && recovery.After != nil && failure.Code != "CURSOR_EXPIRED" {
				recovery.After = &after
			}
			code := outputReadExitCode(job)
			if !retainedOutputError(failure.Code) {
				code = protocol.ExitCode(protocol.Response{Error: failure})
			}
			if c.json {
				result := jobResult{Job: job, OutputError: failure, Recovery: &recovery}
				switch failure.Code {
				case "SECRETS_LOCKED", "TRUST_REQUIRED", "WORKSPACE_AUTHORIZATION_REQUIRED", "WORKSPACE_ACCESS_DENIED", "PERMISSION_DENIED", "REDACTION_CONFIG_CHANGED", "REDACTION_MODEL_UNAVAILABLE":
					// The earlier status projection can itself contain a path,
					// target address or diagnostic no longer safe to publish.
					result.Job = protocol.Job{ID: job.ID, State: job.State, RemoteExitCode: job.RemoteExitCode, WaitTimedOut: job.WaitTimedOut, Redacted: true}
				}
				if !retainedOutputError(failure.Code) {
					result.Error = failure
				}
				if keep {
					combined.NextAfter, combined.HasMore = cursor, true
					result.Output = &combined
				}
				if err := emitJSON(result); err != nil {
					return err
				}
			} else {
				if _, err := fmt.Fprintf(c.errOut, "%s: %s；任务状态仍可查看\n%s\n", failure.Code, failure.Message, recovery.hint()); err != nil {
					return err
				}
			}
			return exit(code)
		}
		if first {
			end = page.LastSeq
			combined = page
			combined.Events = []protocol.OutputEvent{}
			first = false
			if !c.json && page.Log != nil {
				var noticeErr error
				switch page.Log.State {
				case "partial":
					_, noticeErr = fmt.Fprintf(c.errOut, "日志部分缺失；已保存至 seq=%d，自 seq=%d 起未确认保存（%s）\n", page.Log.CommittedSeq, page.Log.MissingFrom, page.Log.Reason)
				case "pruned":
					_, noticeErr = fmt.Fprintln(c.errOut, "输出已按日志保留规则清理；任务执行记录仍保留")
				case "unretained":
					_, noticeErr = fmt.Fprintln(c.errOut, "此任务没有持久保存的输出，无法回看")
				}
				if noticeErr != nil {
					return noticeErr
				}
			}
		}
		combined.Log, combined.Preparing, combined.PreparedThrough = page.Log, page.Preparing, page.PreparedThrough
		combined.ModelPartial = combined.ModelPartial || page.ModelPartial
		combined.Redacted = combined.Redacted || page.Redacted
		combined.HasMore = page.HasMore
		combined.DeliveredThrough = page.DeliveredThrough
		if page.Preparing {
			// Continue actual preparation progress, never spin on an unchanged
			// cursor or pretend an unfinished output is a successful empty result.
			if settle && page.PreparedThrough > prepared && ctx.Err() == nil {
				prepared = page.PreparedThrough
				continue
			}
			return finish(true)
		}
		advanced := false
		for _, ev := range page.Events {
			if ev.Seq > end {
				combined.HasMore = true
				break
			}
			if ev.Seq <= cursor {
				return protocol.Fail("PROTOCOL_MISMATCH", "输出游标回退，已停止读取")
			}
			data := []byte(ev.Text)
			if raw {
				data = ev.Data
			}
			if len(data) > remaining {
				combined.HasMore = true
				if err := c.outputTruncated(job.ID, cursor); err != nil {
					return err
				}
				return finish(false)
			}
			if c.json {
				combined.Events = append(combined.Events, ev)
			} else if n, err := c.out.Write(data); err != nil {
				return err
			} else if n != len(data) {
				return io.ErrShortWrite
			}
			remaining -= len(data)
			cursor, advanced = ev.Seq, true
		}
		if settle && cursor < end && !page.HasMore && (page.Log == nil || page.Log.State == "complete" || page.Log.State == "recording") {
			return finish(true)
		}
		if !advanced && page.HasMore && cursor < end {
			return finish(true)
		}
		if cursor >= end || !page.HasMore || c.json && !settle {
			return finish(false)
		}
		if remaining == 0 {
			if err := c.outputTruncated(job.ID, cursor); err != nil {
				return err
			}
			return finish(false)
		}

	}
}

// Keep the established exit status for historical read failures.
func retainedOutputError(code string) bool {
	return code == "OUTPUT_NOT_RETAINED" || code == "CURSOR_EXPIRED" || code == "REDACTION_CONTEXT_LOST" || code == "REDACTION_MODEL_UNAVAILABLE"
}
func (c *cli) outputTruncated(id string, cursor uint64) error {
	_, err := fmt.Fprintf(c.errOut, "输出已截断（单次上限 256 KiB）；续读: wingsh job %s --after %d\n", id, cursor)
	return err
}

func outputReadExitCode(job protocol.Job) int {
	if code := jobExitCode(job); code != 0 {
		return code
	}
	return 1
}
