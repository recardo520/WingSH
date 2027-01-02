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
	var sudoSecret, sudoEnvironment, purpose, runAs string
	var sudoArgv []string
	var stdin, async, wait, raw, cancel bool
	var after uint64
	limit := 50
	waitTimeout, runTimeout := 60*time.Second, 10*time.Minute
	switch command {
	case "run":
		fs.StringVar(&purpose, "provision-purpose", "", "Purpose for provisioning a missing sudo password in the same review")
		fs.StringVar(&sudoSecret, "sudo-secret", "", "Project secret key for sudo authentication")
		fs.StringVar(&sudoEnvironment, "environment", "", "Environment containing the sudo secret")
		fs.StringVar(&runAs, "run-as", "root", "Execution identity for controlled sudo")
		fs.StringVar(&name, "name", "", "Job name (up to 100 characters)")
		fs.StringVar(&connection, "connection", "", "Connection ID")
		fs.StringVar(&file, "file", "", "Script path; - reads stdin")
		fs.BoolVar(&stdin, "stdin", false, "Read the script from stdin")
		fs.StringVar(&interpreter, "interpreter", "/bin/sh", "Absolute system sh/bash/python3 path; script delivery consumes stdin, so remote reads see EOF")
		fs.StringVar(&cwd, "cwd", "", "Absolute remote directory")
		fs.Var(repeatableFlag(func(value string) error {
			envOptions = append(envOptions, value)
			return nil
		}), "env", "Repeatable KEY=VALUE assignment; never pass raw secrets")
		fs.StringVar(&envFile, "env-file", "", "File containing a JSON string map of environment variables")
		fs.StringVar(&key, "idempotency-key", "", "Submission idempotency key (generated if omitted)")
		fs.BoolVar(&async, "async", false, "Return immediately after submission")
		fs.DurationVar(&waitTimeout, "wait-timeout", waitTimeout, "Wait timeout (does not cancel the job)")
		fs.DurationVar(&runTimeout, "run-timeout", runTimeout, "Execution timeout")
	case "jobs":
		fs.StringVar(&host, "host", "", "Host name or ID")
		fs.StringVar(&state, "state", "", "Job state")
		fs.StringVar(&key, "idempotency-key", "", "Exact idempotency key")
		fs.IntVar(&limit, "limit", 50, "1–200")
		fs.StringVar(&pageToken, "page-token", "", "Page token")
	case "job":
		fs.BoolVar(&wait, "wait", false, "Wait for a terminal job state")
		fs.DurationVar(&waitTimeout, "timeout", waitTimeout, "Timeout for this wait")
		fs.Uint64Var(&after, "after", 0, "Read events after this sequence number")
		fs.BoolVar(&raw, "raw", false, "Raw bytes; JSON includes base64 data")
		fs.BoolVar(&cancel, "cancel", false, "Request cancellation")
	}
	return func(args []string) error {
		if command == "jobs" {
			if len(args) != 0 {
				return invalid("jobs takes no positional arguments")
			}
			if limit < 1 || limit > 200 {
				return invalid("Limit must be 1-200")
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
				recovery := recoveryInfo{Stage: "jobs.list", Admission: "unknown", Key: key, Next: "verify_remote", Manual: false}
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
			if present(fs, "run-as") && sudoSecret == "" {
				return invalid("--run-as requires --sudo-secret")
			}
			if async && present(fs, "wait-timeout") {
				return invalid("--async conflicts with --wait-timeout")
			}
			if (stdin || file == "-") && envFile == "-" {
				return invalid("Script and --env-file cannot both read stdin")
			}
			if cwd != "" && (len(cwd) > 64<<10 || !utf8.ValidString(cwd) || strings.ContainsAny(cwd, "\x00\r\n") || !strings.HasPrefix(cwd, "/") && !strings.HasPrefix(cwd, "sx-")) {
				return invalid("--cwd must be an absolute remote path or privacy alias")
			}
			if len(args) > 0 && (len(args) == 2 || stdin || file != "") && strings.TrimSpace(args[0]) == "" {
				return invalid("Host cannot be empty")
			}
			var err error
			name, err = protocol.NormalizeJobName(name)
			if err != nil {
				return invalid("Job name must be valid UTF-8, at most 100 characters without control characters")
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
				if len(args) == 0 || strings.TrimSpace(args[0]) == "" || sourceCount > 1 {
					return invalid("Controlled sudo requires a host and one executable source")
				}
				target = args[0]
				if sourceCount > 0 {
					if len(args) != 1 {
						return invalid("Specify only the host with --stdin or --file")
					}
				} else {
					if len(args) < 2 {
						return invalid("Controlled sudo requires a program with arguments or a script")
					}
					if len(args) == 2 && (!strings.HasPrefix(args[1], "/") || strings.ContainsAny(args[1], " \t\r\n")) {
						script = args[1]
					} else {
						sudoArgv = append([]string(nil), args[1:]...)
						script = strings.Join(sudoArgv, " ")
					}
					sourceCount++
				}
			case sourceCount > 0:
				if len(args) > 1 {
					return invalid("Specify at most one host with --stdin or --file")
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
				return invalid("run requires a quoted script, --stdin or --file")
			}
			if sourceCount != 1 {
				return invalid("Specify exactly one script source: inline, --stdin or --file")
			}
			if target == "" && !(present(fs, "connection") && connection != "") && os.Getenv("WINGSH_HOST") == "" {
				return invalid("run requires a host and script; omit the host only with explicit --connection or WINGSH_HOST")
			}
			if _, err := protocol.ExecInterpreterArgs(interpreter); err != nil {
				return invalid("Expected the absolute path of a supported system sh, bash or python3 interpreter")
			}
			if runTimeout < time.Millisecond || runTimeout > 24*time.Hour {
				return invalid("Execution timeout must be 1ms-24h")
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
				return invalid("Script must be nonempty UTF-8 without NUL, at most 4 MiB")
			}
			var env map[string]string
			if envFile != "" {
				data, err := c.readFile(envFile, 64<<10)
				if err != nil {
					return err
				}
				var values map[string]any
				if err = json.Unmarshal(data, &values); err != nil || values == nil {
					return invalid("Environment must be a JSON object with string values")
				}
				env = make(map[string]string, len(values))
				for k, v := range values {
					value, ok := v.(string)
					if !ok {
						return invalid("Environment must be a JSON object with string values")
					}
					env[k] = value
				}
			}
			for _, item := range envOptions {
				k, v, ok := strings.Cut(item, "=")
				if !ok || k == "" {
					return invalid("--env requires KEY=VALUE")
				}
				if env == nil {
					env = map[string]string{}
				}
				if _, exists := env[k]; exists {
					return invalid("Duplicate environment variable: " + k)
				}
				env[k] = v
			}
			envBytes := 0
			for k, v := range env {
				if !environmentName.MatchString(k) || strings.ContainsRune(v, 0) {
					return invalid("Invalid environment variable name or value")
				}
				envBytes += len(k) + len(v) + 1
			}
			if envBytes > 64<<10 {
				return invalid("Environment overrides exceed 64 KiB")
			}
			c.operationKey = key
			if sudoSecret != "" {
				if err := c.requireCapability(protocol.SudoCapability); err != nil {
					return err
				}
			}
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
				p.Sudo = &protocol.SudoExecution{User: runAs, Argv: sudoArgv, Cwd: cwd, Env: env}
				if len(sudoArgv) == 0 {
					p.Sudo.Script, p.Sudo.Interpreter = script, interpreter
				}
				if err := p.Sudo.Validate(); err != nil {
					return err
				}
				if err := protocol.ValidateSudo(sudoEnvironment, sudoSecret, script); err != nil {
					return err
				}
				p.Script, p.Cwd, p.Env = "", "", nil
			}
			if present(fs, "interpreter") && sudoSecret == "" {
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
				return invalid("job requires one job ID")
			}
			if cancel && (wait || present(fs, "after") || raw || present(fs, "timeout")) {
				return invalid("--cancel conflicts with wait and output options")
			}
			if present(fs, "timeout") && !wait {
				return invalid("--timeout requires --wait")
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
				fmt.Fprintf(c.errOut, "wait_for=job_approval Waiting for Desktop approval (up to %s)\n", waitTimeout)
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
			fmt.Fprintf(c.errOut, "Pending Desktop approval; after review use wingsh job %s --wait\n", job.ID)
			return exit(124)
		}
		if job.WaitTimedOut {
			fmt.Fprintf(c.errOut, "Wait timed out; job not cancelled. Continue with wingsh job %s --wait\n", job.ID)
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
			if _, err := fmt.Fprintf(c.errOut, "Output still preparing; job not rerun. Continue with wingsh job %s --after %d\n", job.ID, cursor); err != nil {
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
			readErr = protocol.Fail("REDACTION_CONFIG_CHANGED", "Privacy scope changed during pagination; read output again")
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
				if _, err := fmt.Fprintf(c.errOut, "%s: %s; job state is still available\n%s\n", failure.Code, failure.Message, recovery.hint()); err != nil {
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
					_, noticeErr = fmt.Fprintf(c.errOut, "Partial log: saved through seq=%d; persistence unconfirmed from seq=%d (%s)\n", page.Log.CommittedSeq, page.Log.MissingFrom, page.Log.Reason)
				case "pruned":
					_, noticeErr = fmt.Fprintln(c.errOut, "Output expired under retention policy; job record retained")
				case "unretained":
					_, noticeErr = fmt.Fprintln(c.errOut, "No persisted output is available for this job")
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
				return protocol.Fail("PROTOCOL_MISMATCH", "Output cursor moved backwards; stopped reading")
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
	_, err := fmt.Fprintf(c.errOut, "Output truncated (256 KiB per read); continue with wingsh job %s --after %d\n", id, cursor)
	return err
}

func outputReadExitCode(job protocol.Job) int {
	if code := jobExitCode(job); code != 0 {
		return code
	}
	return 1
}
