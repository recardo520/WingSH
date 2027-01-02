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

func cliCapabilities() []string {
	return []string{"agent-recovery-v2", "private-terminal-leases", "terminal-open-review", "structured-inspection", "secret-request-lookup", "remote-file-hash", "describe-v1", "secret-wait", protocol.SudoCapability, protocol.CredentialUseCapability, protocol.FilePrivilegeCapability, protocol.PendingCapability, protocol.KubeCapability, protocol.KubeOpsCapability, protocol.KubePolicyCapability, protocol.KubeResourceCapability}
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
	fs.StringVar(&c.workspaceName, "workspace", "", "Workspace name or ID")
	fs.BoolVar(&c.all, "all", false, "List all resources authorized for this session")
	fs.BoolVar(&c.json, "json", false, "Emit JSON")
	fs.BoolVar(&c.ansi, "ansi", false, "Include ANSI screen data")
	fs.StringVar(&c.dir, "data-dir", "", "Desktop data directory")
	fs.StringVar(&c.caller, "caller", "", "Audit label; inferred from the agent environment")
	fs.StringVar(&c.session, "session", "default", "Auto-detected conversation; only on SESSION_REQUIRED, use one unique stable name per conversation")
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
			fail(invalid("Unknown option: --" + name))
			continue
		}
		boolean, ok := f.Value.(interface{ IsBoolFlag() bool })
		if !hasValue {
			if ok && boolean.IsBoolFlag() {
				value = "true"
			} else {
				i++
				if i >= len(args) {
					fail(invalid(a + " requires a value"))
					break
				}
				value = args[i]
			}
		}
		if _, repeatable := f.Value.(repeatableFlag); !repeatable && present(fs, name) {
			fail(invalid("Duplicate option: --" + name))
			continue
		}
		switch name {
		case "connection", "id", "request-id", "input-lease", "file", "out", "env-file", "cwd", "hosts", "unit", "workspace", "idempotency-key":
			if strings.TrimSpace(value) == "" {
				fail(invalid("--" + name + " cannot be empty"))
				continue
			}
		}
		if name == "idempotency-key" && (len(value) > 128 || strings.ContainsAny(value, "\x00\r\n")) {
			fail(invalid("Idempotency keys must be at most 128 bytes without NUL or line breaks"))
			continue
		}
		if err := fs.Set(name, value); err != nil {
			fail(invalid(err.Error()))
		}
	}
	return positional, firstErr
}

func (c *cli) printHelp() error {
	var b strings.Builder
	b.WriteString("WingSH agent CLI: wingsh COMMAND [OPTIONS] --json\n")
	b.WriteString("Use wingsh describe COMMAND [SUBCOMMAND] --json for flags, constraints, results and recovery.\n")
	for _, spec := range commandSpecs() {
		fmt.Fprintf(&b, "  %s\n", spec.Usage)
	}
	b.WriteString("Desktop controls authorization. Follow recovery; never replay uncertain submissions.\n")
	help := b.String()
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
			return invalid("Unknown global option: --" + name)
		}
		next := leading + 1
		boolean, ok := f.Value.(interface{ IsBoolFlag() bool })
		if !inline && !(ok && boolean.IsBoolFlag()) {
			next++
		}
		if next > len(args) {
			return invalid(args[leading] + " requires a value")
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
	if command == "auth" || command == "k8s" || command == "term" || command == "report" || command == "file" || command == "secrets" {
		if len(rest) == 0 {
			return invalid("Missing " + command + " subcommand")
		}
		sub := rest[0]
		if sub == "--help" || sub == "-h" {
			if _, err := parse(fs, rest[1:]); err != nil {
				return err
			}
			return c.describe([]string{command})
		} else if strings.HasPrefix(sub, "-") {
			if _, err := parse(fs, rest); err != nil {
				return err
			}
			return invalid("Missing " + command + " subcommand")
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
		return invalid("Unsupported command: " + command)
	}
	fs.Bool("help", false, "Show command usage")
	fs.Bool("h", false, "Show command usage")
	p, err := parse(fs, rest)
	if err != nil {
		return err
	}
	if fs.Lookup("help").Value.String() == "true" || fs.Lookup("h").Value.String() == "true" {
		if command != "help" && command != "term use" {
			return c.describe(strings.Fields(command))
		}
		return c.printHelp()
	}
	if command == "version" || command == "help" || command == "describe" {
		return action(p)
	}
	if present(fs, "ansi") && command != "term screen" && command != "term open" && command != "term attach" && command != "term send" {
		return invalid("--ansi only applies to terminal screens")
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
			return protocol.Fail("SESSION_REQUIRED", "Cannot identify the conversation. Set a unique --session for this conversation and reuse it. The first workspace access checks the directory. --caller is only an audit label")
		}
		c.session = protocol.ID("invocation")
		c.anonymousSession = true
	}
	if !validSessionName(c.session) {
		return invalid("Session names must contain 1-64 ASCII letters, digits, underscores or hyphens")
	}
	if c.all && present(fs, "workspace") {
		return invalid("--all conflicts with --workspace")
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
		fmt.Fprintln(c.errOut, "model_partial=true: model detection timed out; remaining text received rules-only filtering")
	}
	if response.Redacted && !c.redacted {
		c.redacted = true
		if !c.json {
			switch {
			case strings.HasPrefix(method, "reports."):
				fmt.Fprintln(c.errOut, "redacted=true: report placeholders cannot be reused")
			case method != "status":
				fmt.Fprintln(c.errOut, "redacted=true: preserve complete sx- aliases. Pass shell-sensitive aliases through environment variables. Refresh expired aliases by reading protected output again")
			}
		}
	}
	if !response.OK {
		if response.Error == nil {
			return errors.New("Desktop returned a failure without an error")
		}
		agentDiagnostic(response.Error)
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
			return protocol.Fail("PROTOCOL_MISMATCH", "Desktop returned an invalid job receipt")
		}
		if p, ok := params.(protocol.ListParams); ok && p.ID != "" && j.ID != p.ID {
			return protocol.Fail("PROTOCOL_MISMATCH", "Job ID does not match the requested job")
		}
		agentReceipt(&j)
		c.jobID = j.ID
		*targetJob = j
		if j.AuditWarning != nil {
			fmt.Fprintln(c.errOut, j.AuditWarning)
		}
	} else if err = json.Unmarshal(data, target); err != nil {
		return protocol.Fail("PROTOCOL_MISMATCH", fmt.Sprintf("Invalid Desktop response (%s): %v", method, err))
	} else {
		agentReceipt(target)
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
			return nil, protocol.Fail("PROTOCOL_MISMATCH", "Desktop repeated a page token")
		}
		seen[page.NextPageToken] = true
		p.PageToken = page.NextPageToken
	}
}
func durationMS(d time.Duration, max time.Duration) (int64, error) {
	if d < time.Millisecond || d > max {
		return 0, invalid(fmt.Sprintf("Timeout must be between 1ms and %s", max))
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
	case "auth http", "auth postgres":
		return c.credentialCommand(fs, command)
	case "describe":
		action = c.describe
	case "k8s get", "k8s create", "k8s update", "k8s patch", "k8s delete", "k8s mutation-receipt":
		return c.kubeResourceCommand(fs, command)
	case "k8s clusters", "k8s list", "k8s logs", "k8s follow", "k8s terminal", "k8s scale", "k8s receipt", "k8s poll", "k8s control", "k8s input", "k8s close":
		action = c.kubeCommand(fs, command)
	case "pending":
		action = c.pendingCommand(fs)
	case "workspaces":
		action = func(p []string) error {
			if len(p) != 0 {
				return invalid("workspaces takes no positional arguments")
			}
			return c.listWorkspaces()
		}
	case "help":
		action = func(p []string) error {
			if len(p) != 0 {
				return invalid("help takes no positional arguments")
			}
			return c.printHelp()
		}
	case "version":
		action = func(p []string) error {
			if len(p) != 0 {
				return invalid("version takes no positional arguments")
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
