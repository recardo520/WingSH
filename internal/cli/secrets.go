package cli

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

func (c *cli) secretsCommand(fs *flag.FlagSet, command string) func([]string) error {
	var src, env, dotenv, from, key, requestID, purpose string
	fields := map[string]string{}
	var wait bool
	var timeout time.Duration
	if command != "secrets apply" {
		fs.BoolVar(&wait, "wait", false, "等待原申请的审批结果，超时不取消")
		fs.DurationVar(&timeout, "timeout", time.Minute, "审批等待时限 1ms–120s，需 --wait")
	}
	if command == "secrets list" {
		fs.StringVar(&requestID, "request-id", "", "查询指定申请的授权状态")
	}
	fs.StringVar(&key, "idempotency-key", "", "幂等键")
	fs.StringVar(&src, "file", "", "申请清单或目标文件")
	fs.StringVar(&env, "environment", "", "项目环境")
	if command == "secrets apply" {
		fs.StringVar(&purpose, "provision-purpose", "", "同时申请创建缺失的机密，注明用途")
		fs.StringVar(&dotenv, "env", "", "目标 dotenv 文件")
		fs.StringVar(&from, "from", "", "整文件机密键名")
		fs.Var(repeatableFlag(func(v string) error {
			k, ref, ok := strings.Cut(v, "=")
			if _, dup := fields[k]; !ok || dup || ref == "" {
				return invalid("需要不重复的 字段=键名")
			}
			fields[k] = ref
			return nil
		}), "set", "目标字段=机密键名，可重复")
	}
	return func(args []string) error {
		if len(args) > 1 || len(args) == 1 && strings.TrimSpace(args[0]) == "" || command == "secrets apply" && len(args) == 0 {
			return invalid("最多指定一台主机，部署时必须指定主机")
		}
		var host string
		if len(args) == 1 {
			host = args[0]
		}
		method := strings.Replace(command, " ", ".", 1)
		p := protocol.SecretParams{RequestID: requestID, Environment: env, HostID: host, IdempotencyKey: key}
		if command != "secrets list" && key == "" {
			p.IdempotencyKey = protocol.ID("secret")
		}
		if command == "secrets list" && ((key == "") != (src == "") || key != "" && requestID != "") {
			return invalid("只读核对需要同时提供 --idempotency-key 和 --file，不能与 --request-id 混用")
		}
		if present(fs, "timeout") && !wait {
			return invalid("--timeout 需要 --wait")
		}
		if wait {
			if command == "secrets list" && !c.secretLookup {
				return invalid("等待时请指定原申请 ID 或幂等键和清单")
			}
			if _, err := durationMS(timeout, 2*time.Minute); err != nil {
				return err
			}
		}
		if command != "secrets list" {
			c.operationKey = p.IdempotencyKey
		}
		switch {
		case command == "secrets request" || command == "secrets list" && key != "":
			if src == "" {
				return invalid("请用 --file 提供不含原值的清单")
			}
			raw, err := c.readFile(src, protocol.MaxTextFileBytes)
			if err != nil {
				return err
			}
			var m protocol.SecretManifest
			if err = protocol.DecodeSecretJSON(raw, &m); err != nil {
				return err
			}
			if env != "" && m.Environment != "" && env != m.Environment {
				return invalid("清单与 --environment 的环境不一致")
			}
			if m.Environment != "" {
				p.Environment = m.Environment
			}
			p.Items = m.Items
		case command == "secrets apply":
			p.Review = true
			p.ProvisionPurpose = purpose
			if dotenv != "" && src == "" && from == "" {
				p.Path, p.Fields = dotenv, fields
			} else if src != "" && dotenv == "" && len(fields) == 0 {
				p.Path, p.From = src, from
			} else {
				return invalid("请选择 --env PATH --set FIELD=KEY 或 --file PATH --from KEY")
			}
		}
		if err := p.Validate(method); err != nil {
			return err
		}
		if err := c.ensureWorkspace(); err != nil {
			return err
		}
		if host != "" {
			h, err := c.resolveHost(host)
			if err != nil {
				return err
			}
			p.HostID = h.ID
		}
		if command != "secrets list" {
			fmt.Fprintln(c.errOut, "idempotency_key="+p.IdempotencyKey)
		}
		if command != "secrets apply" {
			var result protocol.SecretStatus
			if err := c.call(method, p, &result, time.Minute); err != nil {
				return err
			}
			if result.HostID != p.HostID || result.Environment != p.Environment ||
				requestID != "" && result.RequestID != requestID ||
				(c.secretLookup || result.State == "pending") && result.RequestID == "" ||
				(command == "secrets request" || c.secretLookup) && result.State == "" {
				return protocol.Fail("PROTOCOL_MISMATCH", "机密申请回执缺失或范围不匹配")
			}
			timedOut := false
			if wait && result.State == "pending" {
				c.secretAccepted, c.secretRequestID = true, result.RequestID
				fmt.Fprintf(c.errOut, "wait_for=secret_review request_id=%s 请在 WingSH 桌面审阅原申请，无需重新提交\n", result.RequestID)
				var err error
				result, timedOut, err = c.waitSecret(result, timeout)
				if err != nil {
					return err
				}
			}
			var recovery *recoveryInfo
			if result.State == "pending" {
				r := secretReview(c.stage, result.RequestID)
				recovery = &r
			}
			err := c.emit(struct {
				protocol.SecretStatus
				WaitTimedOut bool          `json:"wait_timed_out,omitempty"`
				Recovery     *recoveryInfo `json:"recovery,omitempty"`
			}{result, timedOut, recovery}, func() error {
				if recovery != nil {
					fmt.Fprintln(c.errOut, recovery.hint())
				}
				if result.RequestID != "" {
					fmt.Fprintln(c.out, result.RequestID, result.State)
				} else if result.State != "" {
					fmt.Fprintln(c.out, result.State)
				}
				for _, item := range result.Items {
					fmt.Fprintln(c.out, item.Key, item.Type, item.Status)
				}
				return nil
			})
			if err != nil {
				return err
			}
			if timedOut {
				return exit(124)
			}
			return nil
		}
		_, reuse, err := c.priorConnection(key, args[0], "")
		if err != nil {
			return err
		}
		if !reuse {
			conn, err := c.selectConnection(args[0], "", connectionOptions{requireReady: true, method: method, key: p.IdempotencyKey})
			if err != nil {
				return err
			}
			p.ConnectionID, p.ConnectRequestID = conn.ID, conn.ConnectRequestID
		}
		var job protocol.Job
		if err = c.call(method, p, &job, time.Minute); err != nil {
			return err
		}
		return c.emitJobReceipt(job, func() error { return c.jobMeta(job) })
	}
}

// After admission the only legal follow-up is an exact read. Never forward
// manifest contents or the submission key, even after an interrupted wait.
func (c *cli) waitSecret(receipt protocol.SecretStatus, timeout time.Duration) (protocol.SecretStatus, bool, error) {
	q := protocol.SecretParams{HostID: receipt.HostID, Environment: receipt.Environment, RequestID: receipt.RequestID}
	ctx, cancel := context.WithTimeout(c.ctx, timeout)
	defer cancel()
	reader := *c
	reader.ctx = ctx
	c.stage = "secrets.list"
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return receipt, true, nil
			}
			return receipt, false, ctx.Err()
		case <-ticker.C:
			var next protocol.SecretStatus
			err := reader.call("secrets.list", q, &next, 10*time.Second)
			c.redacted = c.redacted || reader.redacted
			if err != nil {
				if ctx.Err() == context.DeadlineExceeded {
					return receipt, true, nil
				}
				return receipt, false, err
			}
			if next.HostID != q.HostID || next.Environment != q.Environment || next.RequestID != q.RequestID || next.State == "" {
				return receipt, false, protocol.Fail("PROTOCOL_MISMATCH", "审批回执与原申请不一致")
			}
			if next.State != "pending" {
				return next, false, nil
			}
			receipt = next
		}
	}
}
