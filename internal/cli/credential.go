package cli

import (
	"flag"
	"fmt"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

func (c *cli) credentialCommand(fs *flag.FlagSet, command string) func([]string) error {
	var p protocol.CredentialUse
	var connection, key, file string
	var async bool
	var headers []string
	p.Kind = strings.TrimPrefix(command, "auth ")
	fs.StringVar(&p.Environment, "environment", "", "Vault environment")
	fs.StringVar(&p.Key, "secret", "", "Vault key for a password, token or username/password entry")
	fs.StringVar(&p.User, "user", "", "Username for a single password; omit for a username/password entry")
	fs.StringVar(&connection, "connection", "", "Authorized host connection for project and policy scope")
	fs.StringVar(&key, "idempotency-key", "", "Unique operation key")
	fs.BoolVar(&async, "async", false, "Return the durable job receipt immediately")
	if p.Kind == "http" {
		fs.StringVar(&p.Method, "method", "GET", "HTTP method")
		fs.StringVar(&p.Auth, "auth", "bearer", "bearer or basic authentication")
		fs.StringVar(&file, "body-file", "", "Optional UTF-8 request body file, - reads stdin")
		fs.Var(repeatableFlag(func(s string) error { headers = append(headers, s); return nil }), "header", "Nonsecret NAME=VALUE header")
	} else {
		fs.StringVar(&file, "statement-file", "", "File containing one SQL statement, - reads stdin")
		fs.BoolVar(&p.ReadOnly, "read-only", false, "Begin a PostgreSQL read-only transaction")
	}
	return func(args []string) error {
		if len(args) != 2 {
			return invalid("Expected HOST and an explicit HTTPS or postgresql URL accessible from Desktop")
		}
		p.URL = args[1]
		if file != "" {
			raw, err := c.readFile(file, protocol.MaxTextFileBytes)
			if err != nil {
				return err
			}
			if p.Kind == "http" {
				p.Body = string(raw)
			} else {
				p.Statement = string(raw)
			}
		}
		if len(headers) > 0 {
			p.Headers = map[string]string{}
		}
		for _, header := range headers {
			name, value, ok := strings.Cut(header, "=")
			if !ok {
				return invalid("Headers require NAME=VALUE")
			}
			if _, exists := p.Headers[name]; exists {
				return invalid("Duplicate HTTP header")
			}
			p.Headers[name] = value
		}
		if err := p.Validate(); err != nil {
			return err
		}
		if err := c.requireCapability(protocol.CredentialUseCapability); err != nil {
			return err
		}
		if key == "" {
			key = protocol.ID("auth")
		}
		c.operationKey = key
		conn, reused, err := c.priorConnection(key, args[0], connection)
		if err == nil && !reused {
			conn, err = c.selectConnection(args[0], connection, connectionOptions{explicit: present(fs, "connection"), requireReady: true, method: "jobs.start", key: key})
		}
		if err != nil {
			return err
		}
		var job protocol.Job
		if err = c.call("jobs.start", protocol.StartParams{CredentialUse: &p, ConnectionID: conn.ID, ConnectRequestID: conn.ConnectRequestID, IdempotencyKey: key, RunTimeoutMS: 60000}, &job, 10*time.Second); err != nil {
			return err
		}
		fmt.Fprintf(c.errOut, "idempotency_key=%s\njob_id=%s\n", key, job.ID)
		if async {
			return c.emitJobReceipt(job, func() error { return c.jobMeta(job) })
		}
		if !job.Terminal() {
			if err = c.call("jobs.wait", protocol.ListParams{ID: job.ID, TimeoutMS: 60000}, &job, time.Minute); err != nil {
				return err
			}
		}
		if err = c.showJobUntil(job, 0, false, job.Terminal(), func(result jobResult) error { return c.emit(result, nil) }); err != nil {
			return err
		}
		if job.WaitTimedOut || job.State == "pending_approval" {
			return exit(124)
		}
		return exit(jobExitCode(job))
	}
}
