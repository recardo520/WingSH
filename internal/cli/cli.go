package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"wingsh/internal/buildinfo"
	"wingsh/internal/ipc"
	"wingsh/internal/protocol"
)

const help = `wingsh — WingSH Skill 的本地执行入口
  version | status | workspaces | ls
  describe [COMMAND [SUBCOMMAND]] [--json]
  pending [--limit N] [--page-token T] [--json]
  connect HOST [--connection C] [--timeout 30s | --no-wait]
  disconnect HOST|CONN [--connection C]
  run HOST (SCRIPT | --stdin | --file PATH) [--name NAME] [--connection C]
      [--cwd ABS] [--interpreter PATH] [--env K=V] [--env-file JSON]
      [--run-timeout 10m] [--async | --wait-timeout 60s] [--idempotency-key K]
  jobs [--host H] [--state S] [--limit N] [--page-token T] [--idempotency-key K]
  job ID ([--wait [--timeout 60s]] [--after N] [--raw] | --cancel)
  inspect (HOST | --hosts H1,H2 [--parallel N]) disk|memory|service|processes|logs|containers|pulse
      [--unit UNIT] [--limit N] [--async] [--idempotency-key K]
  run HOST --sudo-secret KEY --environment ENV [--provision-purpose PURPOSE] -- /usr/bin/systemctl ACTION SERVICE
  secrets request [HOST] [--environment ENV] --file MANIFEST [--idempotency-key K] [--wait [--timeout 60s]]
  secrets list [HOST] --environment ENV [--request-id ID [--wait [--timeout 60s]]]
  secrets list [HOST] [--environment ENV] --idempotency-key K --file MANIFEST [--wait [--timeout 60s]]
  secrets apply HOST --environment ENV [--provision-purpose PURPOSE] (--env ABS --set FIELD=KEY ... | --file ABS --from KEY) [--idempotency-key K]
  file get HOST ABS [--if-sha256 HASH] [--out LOCAL [--binary]]
  file put HOST ABS --file LOCAL|- [--binary] [--mode 0600] [--if-sha256 HASH]
  file patch HOST ABS --file DIFF|- [--if-sha256 HASH]
  file rollback HOST CHANGE_ID
  report export --jobs ID1,ID2 [--out LOCAL]
  term ls [--host H] [--history] | term open HOST [--connection C] [--cols N] [--rows N] [--no-use]
  term attach (HOST NUMBER | HOST#NUMBER | --id T) [--read-only] [--timeout 120s] [--no-use]
  term close [--id T]
  term send (--line TEXT | --text TEXT | --key KEY | --stdin | --file PATH) [--id T] [--no-wait | --idle D --timeout D]
  term screen [--id T] [--wait [--idle 300ms] [--timeout 10s]] [--ansi]
全局：--json --session NAME --caller LABEL --data-dir DIR [--workspace NAME_OR_ID | --all]
单机巡检与文件操作可指定 --connection；文件变更可用 --idempotency-key。
授权、审批和输入交接由桌面处理。按 recovery 续查原任务；超时或受理未知不重跑。
`

func cliCapabilities() []string {
	return []string{"agent-recovery-v1", "private-terminal-leases", "structured-inspection", "secret-request-lookup", "remote-file-hash", "describe-v1", "secret-wait", protocol.PendingCapability}
}

type cli struct {
	ctx               context.Context
	workspaceName     string
	workspaceExplicit bool
	workspaceResolved bool
	all               bool
	workspace         *protocol.Workspace
	// Only the discovery snapshot is shared by inspect workers. Core still
	// authorizes every action against the live session and host policy.
	workspaceHosts                         map[string]bool
	discoveredHosts                        []protocol.Host
	stage, operationKey, jobID, terminalID string
	lookupJobID                            string // requested ID is not an admission receipt
	lookupByKey                            bool
	secretLookup                           bool
	secretAccepted                         bool
	secretRequestID                        string
	inputReceipt                           *protocol.TerminalWriteResult

	in                    io.Reader
	out, errOut           io.Writer
	connectionProgress    func(string)
	dir, caller, session  string
	json, ansi            bool
	rememberTerminal      bool
	sessionToken          string
	connectRequest        *protocol.ConnectParams
	terminalAttachRequest *protocol.TerminalAttachParams
	attachOutcome         *protocol.TerminalAttachResult
	anonymousSession      bool
	redacted              bool
}

// Run executes the CLI with the supplied streams and returns its process exit code.
func Run(args []string, in io.Reader, out, errOut io.Writer) int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	c := &cli{ctx: ctx, in: in, out: out, errOut: errOut}
	if err := c.execute(args); err != nil {
		var result *exitStatus
		if errors.As(err, &result) {
			return result.code
		}
		var failure *protocol.Error
		if !errors.As(err, &failure) {
			failure = protocol.Fail("INTERNAL_ERROR", err.Error())
		}
		if c.attachOutcome != nil {
			failure = protocol.Fail(failure.Code, err.Error())
		}
		if c.json {
			recovery := c.recovery(failure)
			body := map[string]any{"error": failure, "recovery": recovery}
			if c.secretAccepted {
				body["request_id"] = c.secretRequestID
			}
			if recovery.JobID != "" {
				body["job_id"] = recovery.JobID
			}
			if c.inputReceipt != nil {
				body["input"] = c.inputReceipt
			}
			if c.attachOutcome != nil {
				body["terminal"] = publicTerminal(*c.attachOutcome.Terminal)
				body["granted_mode"] = c.attachOutcome.GrantedMode
				body["reused"] = c.attachOutcome.Reused
			}
			if c.redacted {
				body["redacted"] = true
			}
			if e := json.NewEncoder(out).Encode(body); e != nil {
				fmt.Fprintln(errOut, e)
				return 70
			}
		} else {
			fmt.Fprintf(errOut, "%s: %s\n", failure.Code, failure.Message)
			fmt.Fprintln(errOut, c.recovery(failure).hint())
		}
		return protocol.ExitCode(protocol.Response{Error: failure})
	}
	return 0
}

type exitStatus struct{ code int }

func (e *exitStatus) Error() string { return fmt.Sprintf("exit %d", e.code) }
func exit(code int) error {
	if code == 0 {
		return nil
	}
	return &exitStatus{code}
}
func invalid(message string) error { return protocol.Fail("INVALID_ARGUMENT", message) }

func globalFlags(fs *flag.FlagSet, c *cli) {
	fs.StringVar(&c.workspaceName, "workspace", "", "工作区名称或 ID")
	fs.BoolVar(&c.all, "all", false, "列出当前会话获授权范围内的全部资源")
	fs.BoolVar(&c.json, "json", false, "输出 JSON")
	fs.BoolVar(&c.ansi, "ansi", false, "附带 ANSI 屏幕")
	fs.StringVar(&c.dir, "data-dir", "", "核心数据目录")
	fs.StringVar(&c.caller, "caller", "", "审计标签，默认从 AI 对话环境识别")
	fs.StringVar(&c.session, "session", "default", "本地会话名称")
}

// Repeatability belongs to a command's flag definition, not its spelling:
// run --env accepts assignments, secrets apply --env selects a single file.
type repeatableFlag func(string) error

func (f repeatableFlag) Set(value string) error { return f(value) }
func (repeatableFlag) String() string           { return "" }

// Parse interspersed flags using each command's own schema. A flag's value is
// always consumed literally; -- protects positional scripts that begin with '-'.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	var firstErr error
	fail := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(positional, args[i+1:]...), firstErr
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			positional = append(positional, a)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		f := fs.Lookup(name)
		if f == nil {
			fail(invalid("未知选项: --" + name))
			continue
		}
		boolean, ok := f.Value.(interface{ IsBoolFlag() bool })
		if !hasValue {
			if ok && boolean.IsBoolFlag() {
				value = "true"
			} else {
				i++
				if i >= len(args) {
					fail(invalid(a + " 缺少值"))
					break
				}
				value = args[i]
			}
		}
		if _, repeatable := f.Value.(repeatableFlag); !repeatable && present(fs, name) {
			fail(invalid("重复选项: --" + name))
			continue
		}
		switch name {
		case "connection", "id", "request-id", "input-lease", "file", "out", "env-file", "cwd", "hosts", "unit", "workspace", "idempotency-key":
			if strings.TrimSpace(value) == "" {
				fail(invalid("--" + name + " 不能为空"))
				continue
			}
		}
		if name == "idempotency-key" && (len(value) > 128 || strings.ContainsAny(value, "\x00\r\n")) {
			fail(invalid("幂等键最多 128 字节，不能含 NUL 或换行"))
			continue
		}
		if err := fs.Set(name, value); err != nil {
			fail(invalid(err.Error()))
		}
	}
	return positional, firstErr
}

func (c *cli) printHelp() error {
	return c.emit(help, func() error { _, err := io.WriteString(c.out, help); return err })
}

func (c *cli) execute(args []string) error {
	fs := flag.NewFlagSet("wingsh", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	globalFlags(fs, c)
	// Parse globals before the verb without examining any command values.
	leading := 0
	for leading < len(args) && strings.HasPrefix(args[leading], "-") {
		name, _, inline := strings.Cut(strings.TrimLeft(args[leading], "-"), "=")
		if name == "h" || name == "help" {
			if _, err := parse(fs, args[leading+1:]); err != nil {
				return err
			}
			return c.printHelp()
		}
		f := fs.Lookup(name)
		if f == nil {
			return invalid("未知全局选项: --" + name)
		}
		next := leading + 1
		boolean, ok := f.Value.(interface{ IsBoolFlag() bool })
		if !inline && !(ok && boolean.IsBoolFlag()) {
			next++
		}
		if next > len(args) {
			return invalid(args[leading] + " 缺少值")
		}
		if _, err := parse(fs, args[leading:next]); err != nil {
			return err
		}
		leading = next
	}
	if leading == len(args) {
		return c.printHelp()
	}
	command := args[leading]
	rest := args[leading+1:]
	if command == "term" || command == "report" || command == "file" || command == "secrets" {
		if len(rest) == 0 {
			return invalid("缺少 " + command + " 子命令")
		}
		sub := rest[0]
		if sub == "--help" || sub == "-h" {
			command = "help"
		} else if strings.HasPrefix(sub, "-") {
			if _, err := parse(fs, rest); err != nil {
				return err
			}
			return invalid("缺少 " + command + " 子命令")
		} else {
			command += " " + sub
		}
		rest = rest[1:]
	}
	action := c.registerCommand(fs, command)
	if action == nil {
		if _, err := parse(fs, rest); err != nil {
			return err
		}
		return invalid("不支持的命令: " + command)
	}
	fs.Bool("help", false, "显示帮助")
	fs.Bool("h", false, "显示帮助")
	p, err := parse(fs, rest)
	if err != nil {
		return err
	}
	if fs.Lookup("help").Value.String() == "true" || fs.Lookup("h").Value.String() == "true" {
		return c.printHelp()
	}
	if command == "version" || command == "help" || command == "describe" {
		return action(p)
	}
	if present(fs, "ansi") && command != "term screen" && command != "term open" && command != "term attach" && command != "term send" {
		return invalid("--ansi 仅用于终端屏幕")
	}
	// Preserve the query identity even when session/workspace checks fail.
	if command == "job" && len(p) == 1 && strings.TrimSpace(p[0]) != "" {
		c.lookupJobID = p[0]
	}
	if command == "jobs" && present(fs, "idempotency-key") {
		c.operationKey = fs.Lookup("idempotency-key").Value.String()
		c.lookupByKey = true
	}
	if command == "secrets list" {
		c.secretRequestID = fs.Lookup("request-id").Value.String()
		c.operationKey = fs.Lookup("idempotency-key").Value.String()
		c.secretLookup = c.secretRequestID != "" || c.operationKey != ""
	}
	if c.dir == "" {
		c.dir, err = ipc.DataDir()
		if err != nil {
			return err
		}
	}
	session, caller := resolveAgentContext()
	if !present(fs, "session") {
		c.session = session
	}
	if !present(fs, "caller") {
		c.caller = caller
	}
	if c.session == "" {
		if command != "status" {
			return protocol.Fail("SESSION_REQUIRED", "无法识别当前 AI 对话。请由 AI 为本次对话生成唯一 --session 名称，并在后续命令中沿用；首次项目访问将核验工作目录。--caller 只作工具标签，不能代替会话身份")
		}
		c.session = protocol.ID("invocation")
		c.anonymousSession = true
	}
	if !validSessionName(c.session) {
		return invalid("session 只允许 1–64 位字母、数字、下划线和连字符")
	}
	if c.all && present(fs, "workspace") {
		return invalid("--all 与 --workspace 不能同时使用")
	}
	c.workspaceExplicit = present(fs, "workspace")
	c.dir, err = filepath.Abs(c.dir)
	if err != nil {
		return err
	}
	if !c.anonymousSession {
		if err = c.ensureSessionIdentity(); err != nil {
			return err
		}
	}
	defer c.cancelPreparedConnection()
	defer c.cancelPendingTerminalAttach()
	return action(p)
}

func (c *cli) call(method string, params, target any, timeout time.Duration) error {
	c.stage = method
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if method == "jobs.output" || method == "terminals.read" {
		timeout += protocol.PrivacyReadTimeout
	}
	parent := c.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, timeout+5*time.Second)
	defer cancel()
	sessionID := c.session
	if c.anonymousSession {
		sessionID = ""
	}
	response := ipc.Call(ctx, c.dir, protocol.Request{ProtocolVersion: protocol.Version, RequestID: protocol.ID("req"), Caller: c.caller, SessionID: sessionID, SessionToken: c.sessionToken, Method: method, Params: data})
	if response.ModelPartial && !c.json {
		fmt.Fprintln(c.errOut, "model_partial=true：模型检测超时，已保留完成的识别，剩余文本仅经过规则检测")
	}
	if response.Redacted && !c.redacted {
		c.redacted = true
		if !c.json {
			switch {
			case strings.HasPrefix(method, "reports."):
				fmt.Fprintln(c.errOut, "redacted=true：排障包展示占位符不可执行")
			case method != "status":
				fmt.Fprintln(c.errOut, "redacted=true：完整 sx-… 代号可引用；含 shell 特殊字符的原值通过 env 传入；代号失效时重新读取受保护输出。使用范围见 WingSH Skill")
			}
		}
	}
	if !response.OK {
		if response.Error == nil {
			return errors.New("核心返回缺少错误信息的失败响应")
		}
		return response.Error
	}
	// A successful final operation has consumed its connection preparation.
	// Cleanup is only for abandoned/failed submissions, not accepted work.
	switch method {
	case "secrets.apply", "jobs.start", "file.read", "file.change.create", "file.rollback", "file.upload.commit", "terminals.open":
		c.connectRequest = nil
	}
	if target == nil {
		return nil
	}
	data, err = json.Marshal(response.Data)
	if err != nil {
		return err
	}
	if targetJob, ok := target.(*protocol.Job); ok {
		var j protocol.Job
		if err = json.Unmarshal(data, &j); err != nil || j.ID == "" {
			return protocol.Fail("PROTOCOL_MISMATCH", "核心未返回有效任务回执")
		}
		if p, ok := params.(protocol.ListParams); ok && p.ID != "" && j.ID != p.ID {
			return protocol.Fail("PROTOCOL_MISMATCH", "核心返回的任务 ID 与原任务不一致")
		}
		c.jobID = j.ID
		*targetJob = j
		if j.AuditWarning != nil {
			fmt.Fprintln(c.errOut, j.AuditWarning)
		}
	} else if err = json.Unmarshal(data, target); err != nil {
		return protocol.Fail("PROTOCOL_MISMATCH", fmt.Sprintf("核心响应格式错误 (%s): %v", method, err))
	}
	return nil
}

func listAll[T any](c *cli, method string, p protocol.ListParams) ([]T, error) {
	items := []T{}
	seen := map[string]bool{}
	p.Limit = 200
	for {
		var page protocol.Page[T]
		if err := c.call(method, p, &page, 10*time.Second); err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
		if page.NextPageToken == "" {
			return items, nil
		}
		if seen[page.NextPageToken] {
			return nil, protocol.Fail("PROTOCOL_MISMATCH", "核心返回重复的分页游标")
		}
		seen[page.NextPageToken] = true
		p.PageToken = page.NextPageToken
	}
}
func durationMS(d time.Duration, max time.Duration) (int64, error) {
	if d < time.Millisecond || d > max {
		return 0, invalid(fmt.Sprintf("超时必须为 1ms–%s", max))
	}
	return d.Milliseconds(), nil
}
func present(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// registerCommand only binds options. Discovery must not initialize a session or perform I/O.
func (c *cli) registerCommand(fs *flag.FlagSet, command string) func([]string) error {
	var action func([]string) error
	switch command {
	case "describe":
		action = c.describe
	case "pending":
		action = c.pendingCommand(fs)
	case "workspaces":
		action = func(p []string) error {
			if len(p) != 0 {
				return invalid("workspaces 不接受位置参数")
			}
			return c.listWorkspaces()
		}
	case "help":
		action = func(p []string) error {
			if len(p) != 0 {
				return invalid("help 不接受位置参数")
			}
			return c.printHelp()
		}
	case "version":
		action = func(p []string) error {
			if len(p) != 0 {
				return invalid("version 不接受位置参数")
			}
			return c.emit(struct {
				buildinfo.Info
				Capabilities []string `json:"capabilities"`
			}{buildinfo.Current(), cliCapabilities()}, func() error {
				_, err := fmt.Fprintf(c.out, "wingsh %s (protocol %s, build %s)\n", protocol.AppVersion, protocol.Version, buildinfo.ID)
				return err
			})
		}
	case "status", "ls", "connect", "disconnect":
		action = c.hostCommand(fs, command)
	case "run", "jobs", "job":
		action = c.jobCommand(fs, command)
	case "report export":
		action = c.reportCommand(fs)
	case "secrets request", "secrets list", "secrets apply":
		action = c.secretsCommand(fs, command)
	case "file get", "file put", "file patch", "file rollback":
		action = c.fileCommand(fs, command)
	case "inspect":
		action = c.inspectCommand(fs)
	case "term open", "term attach", "term use", "term send", "term screen", "term ls", "term close":
		action = c.termCommand(fs, command)
	}
	return action
}
