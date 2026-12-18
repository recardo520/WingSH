package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"wingsh/internal/protocol"
)

type inspectionOutcome struct {
	Evidence          *jobEvidence    `json:"evidence,omitempty"`
	Recovery          *recoveryInfo   `json:"recovery,omitempty"`
	WaitTimedOut      bool            `json:"wait_timed_out,omitempty"`
	RemoteExitCode    *int            `json:"remote_exit_code,omitempty"`
	TerminationReason string          `json:"termination_reason,omitempty"`
	ErrorCode         string          `json:"error_code,omitempty"`
	ModelPartial      bool            `json:"model_partial,omitempty"`
	HasMore           bool            `json:"has_more,omitempty"`
	NextAfter         *uint64         `json:"next_after,omitempty"`
	Preparing         bool            `json:"preparing,omitempty"`
	Host              string          `json:"host"`
	Key               string          `json:"idempotency_key,omitempty"`
	JobID             string          `json:"job_id,omitempty"`
	Output            string          `json:"output,omitempty"`
	State             string          `json:"state"`
	Error             string          `json:"error,omitempty"`
	Redacted          bool            `json:"redacted"`
	AuditWarning      *protocol.Error `json:"audit_warning,omitempty"`
	OutputError       *protocol.Error `json:"output_error,omitempty"`
	meta              string
	code              int
}

func (r *inspectionOutcome) collectJob(job protocol.Job) {
	r.JobID, r.State = job.ID, job.State
	r.Evidence = evidenceFor(job)
	r.WaitTimedOut, r.RemoteExitCode, r.TerminationReason = job.WaitTimedOut, job.RemoteExitCode, job.TerminationReason
	r.Redacted = r.Redacted || job.Redacted
	if job.Error != nil {
		r.Error, r.ErrorCode = job.Error.Message, job.Error.Code
	}
}

func (r *inspectionOutcome) collect(result jobResult) error {
	// Only publish the projection still allowed after the output read.
	r.collectJob(result.Job)
	r.OutputError, r.Recovery = result.OutputError, result.Recovery
	page := result.Output
	if page == nil {
		return nil
	}
	r.ModelPartial = page.ModelPartial
	r.Redacted = r.Redacted || page.Redacted
	if page.HasMore || page.Preparing {
		r.HasMore = true
		r.NextAfter = &page.NextAfter
		r.Preparing = page.Preparing
	}
	var text strings.Builder
	for _, ev := range page.Events {
		text.WriteString(ev.Text)
	}
	r.Output = text.String()
	return nil
}

func (c *cli) inspectCommand(fs *flag.FlagSet) func([]string) error {
	unit := fs.String("unit", "", "服务名称")
	limit := fs.Int("limit", 0, "日志或进程条数")
	connection := fs.String("connection", "", "物理连接")
	hosts := fs.String("hosts", "", "明确选择多台主机，逗号分隔")
	parallel := fs.Int("parallel", 3, "多机并发，1–8")
	key := fs.String("idempotency-key", "", "提交幂等键")
	async := fs.Bool("async", false, "仅提交任务")
	return func(args []string) error {
		if present(fs, "parallel") && !present(fs, "hosts") {
			return invalid("--parallel 需要 --hosts")
		}
		if *parallel < 1 || *parallel > 8 {
			return invalid("parallel 须为 1–8")
		}
		targets := []string{}
		kind := ""
		if *hosts != "" {
			if len(args) != 1 || *connection != "" {
				return invalid("多机巡检用法：inspect --hosts H1,H2 KIND；不能指定单条连接")
			}
			targets = strings.Split(*hosts, ",")
			kind = args[0]
		} else {
			if len(args) != 2 {
				return invalid("巡检用法：inspect HOST KIND [--unit NAME]")
			}
			targets = []string{args[0]}
			kind = args[1]
		}
		for i, target := range targets {
			targets[i] = strings.TrimSpace(target)
			if targets[i] == "" {
				return invalid("巡检主机不能为空")
			}
		}
		if present(fs, "limit") && *limit == 0 {
			return invalid("巡检条数须为 1–200")
		}
		if len(targets) > 20 {
			return invalid("每批最多巡检 20 台主机")
		}
		spec, err := protocol.NormalizeInspect(protocol.InspectSpec{Kind: kind, Unit: *unit, Limit: *limit})
		if err != nil {
			return err
		}
		if err = c.ensureWorkspace(); err != nil {
			return err
		}
		// Resolve/freeze the complete scope before submitting the first job.
		seen := map[string]bool{}
		for i, target := range targets {
			h, e := c.resolveHost(target)
			if e != nil {
				return e
			}
			if seen[h.ID] {
				return invalid("主机重复：" + h.ID)
			}
			seen[h.ID] = true
			targets[i] = h.ID
		}
		batchKey := *key
		if batchKey == "" {
			batchKey = protocol.ID("inspect")
		}
		fmt.Fprintln(c.errOut, "retry_idempotency_key="+batchKey)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		results := make([]inspectionOutcome, len(targets))
		queue := make(chan int, len(targets))
		for i := range targets {
			queue <- i
		}
		close(queue)
		var wg sync.WaitGroup
		var progressMu sync.Mutex
		for worker := 0; worker < min(*parallel, len(targets)); worker++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range queue {
					if ctx.Err() != nil {
						results[i] = inspectionOutcome{Host: targets[i], State: "not_started", code: 130}
						continue
					}
					local := *c
					local.ctx = ctx
					local.json = c.json
					local.redacted = false
					var out, meta bytes.Buffer
					local.out = &out
					local.errOut = &meta
					// Per-host diagnostics are buffered, but approval prompts must
					// reach the user before the waiting connection expires.
					local.connectionProgress = func(message string) {
						progressMu.Lock()
						defer progressMu.Unlock()
						fmt.Fprintf(c.errOut, "host=%s %s\n", targets[i], message)
					}
					taskKey := batchKey
					if len(targets) > 1 {
						digest, _ := protocol.Digest(struct{ Host, Key string }{targets[i], batchKey})
						taskKey = "inspect-" + digest
					}
					results[i] = local.inspectOne(targets[i], spec, *connection, present(fs, "connection"), taskKey, *async, *key != "")
					if !c.json {
						results[i].Output = out.String()
					}
					results[i].meta = meta.String()
					results[i].Redacted = results[i].Redacted || local.redacted
				}
			}()
		}
		wg.Wait()
		code := 0
		for _, result := range results {
			if result.code != 0 {
				code = result.code
				break
			}
		}
		for _, r := range results {
			c.redacted = c.redacted || r.Redacted
		}
		if c.json {
			if err = c.emit(results, nil); err != nil {
				return err
			}
		} else {
			for _, r := range results {
				if len(results) > 1 {
					fmt.Fprintf(c.out, "=== %s [%s] ===\n", r.Host, r.State)
				}
				fmt.Fprint(c.out, r.Output)
				fmt.Fprint(c.errOut, r.meta)
				if r.Error != "" {
					fmt.Fprintln(c.errOut, r.Error)
				}
			}
		}
		return exit(code)
	}
}
func (c *cli) inspectOne(host string, spec protocol.InspectSpec, connection string, explicit bool, key string, async, lookup bool) inspectionOutcome {
	r := inspectionOutcome{Host: host, Key: key, State: "not_started", code: 1}
	defer c.cancelPreparedConnection()
	c.operationKey = key
	fail := func(err error) inspectionOutcome {
		r.Error = err.Error()
		var e *protocol.Error
		if !errors.As(err, &e) {
			e = protocol.Fail("INTERNAL_ERROR", r.Error)
		}
		recovery := c.recovery(e)
		r.Recovery, r.ErrorCode = &recovery, e.Code
		if recovery.Admission == "unknown" {
			r.State = "unknown"
		}
		fmt.Fprintln(c.errOut, recovery.hint())
		return r
	}
	var conn protocol.Connection
	var reused bool
	var err error
	if lookup {
		conn, reused, err = c.priorConnection(key, host, contextValue(connection, explicit, "WINGSH_CONNECTION", ""))
	}
	if err == nil && !reused {
		conn, err = c.selectConnection(host, connection, connectionOptions{explicit: explicit, requireReady: true, method: "jobs.start", key: key})
	}
	if err != nil {
		return fail(err)
	}
	fmt.Fprintln(c.errOut, "idempotency_key="+key)
	p := protocol.StartParams{Name: "巡检 · " + spec.Kind, ConnectionID: conn.ID, ConnectRequestID: conn.ConnectRequestID, IdempotencyKey: key, Inspection: &spec}
	var job protocol.Job
	if err = c.call("jobs.start", p, &job, 10*time.Second); err != nil {
		return fail(err)
	}
	c.redacted = c.redacted || job.Redacted
	reusedJob := job.Reused
	r.JobID, r.State = job.ID, job.State
	r.Evidence = evidenceFor(job)
	fmt.Fprintln(c.errOut, "job_id="+job.ID)
	if !async && job.AuditWarning == nil && job.State != "pending_approval" && !job.Terminal() {
		err = c.call("jobs.wait", protocol.ListParams{ID: job.ID, WorkspaceID: c.workspaceID(), TimeoutMS: 60000}, &job, time.Minute)
	}
	if job.AuditWarning != nil {
		r.collectJob(job)
		r.AuditWarning, r.code = job.AuditWarning, 70
		r.Recovery = c.jobRecovery(job)
		return r
	}
	if c.ctx != nil && c.ctx.Err() != nil {
		r.State = job.State
		r.Recovery = c.jobRecovery(job)
		if r.Recovery == nil {
			r.Recovery = &recoveryInfo{Stage: "jobs.wait", Admission: "accepted", JobID: job.ID, Next: "query_job"}
		}
		if !reusedJob && !job.Terminal() {
			cleanup := *c
			cleanup.ctx = context.Background()
			if e := cleanup.call("jobs.cancel", protocol.ListParams{ID: job.ID, WorkspaceID: c.workspaceID()}, nil, 5*time.Second); e != nil {
				fmt.Fprintln(c.errOut, "取消请求失败：", e)
			} else {
				r.State = "cancel_requested"
				r.Recovery = &recoveryInfo{Stage: "jobs.cancel", Admission: "accepted", JobID: job.ID, Next: "query_job"}
			}
		}
		r.code = 130
		return r
	}
	if err != nil {
		return fail(err)
	}
	r.State = job.State
	r.Recovery = c.jobRecovery(job)
	if async {
		r.collectJob(job)
	} else {
		if err = c.showJobUntil(job, 0, false, job.Terminal(), r.collect); err != nil {
			var status *exitStatus
			if errors.As(err, &status) {
				r.code = status.code
			} else {
				return fail(err)
			}
			return r
		}
	}
	// Machine async mode reports admission; retain the historical text exit
	// status for scripts that use 124 to detect pending approval.
	if (!async || !c.json) && (job.State == "pending_approval" || job.WaitTimedOut) {
		r.code = 124
		fmt.Fprintf(c.errOut, "待审批或仍在执行；继续：wingsh job %s --wait\n", job.ID)
	} else if async {
		r.code = 0
	} else {
		r.code = jobExitCode(job)
	}
	return r
}
