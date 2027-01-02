package core

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wingsh/internal/protocol"
)

func (c *Core) openTaskCredential(t *task, key string) ([]byte, error) {
	unlock := c.lockHostPath(t.job.HostID)
	defer unlock()
	if err := c.checkTaskWorkspace(t); err != nil {
		return nil, err
	}
	if err := c.checkSecretTask(t, key); err != nil {
		return nil, err
	}
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := t.secretUse.check(s.catalog, t.job.HostID, false); err != nil {
		return nil, err
	}
	a, err := s.cipher()
	if err != nil {
		return nil, err
	}
	e := s.catalog.find(t.secretUse.Workspace, t.secretUse.Environment, key)
	if e == nil {
		return nil, secretDenied()
	}
	return e.open(a)
}

// Revalidate at each client dispatch. Revocation also cancels in-flight I/O,
// whose remote effects must still be reported from the available receipt.
func (c *Core) checkCredentialDispatch(t *task) error {
	unlock := c.lockHostPath(t.job.HostID)
	defer unlock()
	if err := c.checkTaskWorkspace(t); err != nil {
		return err
	}
	if err := c.checkSecretTask(t, t.execution.CredentialUse.Key); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || !c.allowed(t.job.HostID) || !c.trustMatches(t) || !c.grantAllows(t) || t.job.State != "running" || t.finalizing {
		return secretDenied()
	}
	return nil
}

type credentialDispatchKey struct{}

func checkCredentialContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if check, ok := ctx.Value(credentialDispatchKey{}).(func() error); ok {
		return check()
	}
	return nil
}

type credentialTransport struct{ base http.RoundTripper }

func (t credentialTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := checkCredentialContext(req.Context()); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}

func (c *Core) runCredentialUse(t *task) {
	p := t.execution.CredentialUse
	if p == nil || p.Display() != t.script || p.Validate() != nil || t.execution.ExecProtocol != "credential_v1" {
		c.finishExec(t, secretDenied(), "start_failed", false)
		return
	}
	secret, err := c.openTaskCredential(t, p.Key)
	if err != nil {
		c.finishExec(t, err, "start_failed", false)
		return
	}
	defer clear(secret)
	ctx, cancel := context.WithTimeout(c.ctx, time.Duration(t.execution.RunTimeoutMS)*time.Millisecond)
	defer cancel()
	ctx = context.WithValue(ctx, credentialDispatchKey{}, func() error { return c.checkCredentialDispatch(t) })
	go func() {
		select {
		case <-t.cancel:
			cancel()
		case <-ctx.Done():
		}
	}()
	var output any
	uncertain := false
	done := make(chan error, 1)
	_, err = c.authorizeAction(t, func() error {
		go func() {
			var callErr error
			if p.Kind == "http" {
				output, uncertain, callErr = credentialHTTP(ctx, *p, secret, nil)
			} else {
				output, uncertain, callErr = credentialPostgres(ctx, *p, secret)
			}
			done <- callErr
		}()
		return nil
	})
	if err == nil {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
	wait:
		for {
			select {
			case err = <-done:
				break wait
			case <-ticker.C:
				accessErr := c.checkTaskWorkspace(t)
				if accessErr == nil {
					accessErr = c.checkSecretTask(t, p.Key)
				}
				c.mu.Lock()
				valid := !c.closed && c.allowed(t.job.HostID) && c.trustMatches(t) && c.grantAllows(t) && t.job.State == "running"
				c.mu.Unlock()
				if accessErr != nil || !valid {
					cancel()
				}
			}
		}
	}
	if output != nil {
		raw, marshalErr := json.Marshal(output)
		if marshalErr != nil && err == nil {
			err = marshalErr
		}
		if marshalErr == nil {
			c.appendOutput(t, "stdout", append(raw, '\n'))
			clear(raw)
		}
	}
	c.mu.Lock()
	if t.job.State == "running" {
		t.job.Started = output != nil || uncertain
	}
	c.mu.Unlock()
	reason := "natural"
	if err != nil && !uncertain && output == nil {
		reason = "start_failed"
	}
	c.finishExec(t, err, reason, uncertain)
}

func credentialAuthentication(p protocol.CredentialUse, secret []byte) (string, string, error) {
	bad := protocol.Fail("INVALID_ARGUMENT", "Invalid authentication credential")
	if p.Validate() != nil {
		return "", "", bad
	}
	username, password := p.User, string(secret)
	if (p.Kind == "postgres" || p.Auth == "basic") && p.User == "" {
		value, err := decodeAccountPassword(secret)
		if err != nil {
			return "", "", bad
		}
		username, password = value.Username, value.Password
	}
	if len(password) == 0 || len(password) > 16384 || !utf8.ValidString(password) || strings.ContainsRune(password, 0) {
		return "", "", bad
	}
	if p.Kind == "http" && (strings.ContainsAny(password, "\r\n") || p.Auth == "basic" && strings.ContainsAny(username, ":\r\n\x00")) {
		return "", "", bad
	}
	return username, password, nil
}

func credentialHTTP(ctx context.Context, p protocol.CredentialUse, secret []byte, client *http.Client) (any, bool, error) {
	username, password, err := credentialAuthentication(p, secret)
	if err != nil || p.Kind != "http" {
		return nil, false, protocol.Fail("INVALID_ARGUMENT", "Invalid HTTP authentication credential")
	}
	if client == nil {
		client = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 65536, ResponseHeaderTimeout: 15 * time.Second}}
	}
	copy := *client
	base := copy.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	copy.Transport = credentialTransport{base: base}
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(ctx, p.Method, p.URL, strings.NewReader(p.Body))
	if err != nil {
		return nil, false, protocol.Fail("INVALID_ARGUMENT", "Invalid HTTP request")
	}
	var submitted atomic.Bool
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		WroteHeaders: func() { submitted.Store(true) },
		WroteRequest: func(httptrace.WroteRequestInfo) { submitted.Store(true) },
	}))
	for key, value := range p.Headers {
		req.Header.Set(key, value)
	}
	if p.Auth == "basic" {
		req.SetBasicAuth(username, password)
	} else {
		req.Header.Set("Authorization", "Bearer "+password)
	}
	if err := checkCredentialContext(ctx); err != nil {
		return nil, false, err
	}
	resp, err := copy.Do(req)
	if err != nil {
		if !submitted.Load() {
			var failure *protocol.Error
			if errors.As(err, &failure) {
				return nil, false, failure
			}
			return nil, false, protocol.Fail("HTTP_UNAVAILABLE", "HTTP connection, TLS or dispatch failed before the request was sent")
		}
		return nil, true, protocol.Fail("REMOTE_STATE_UNKNOWN", "HTTP receipt unavailable. Query the original job and verify the target before any new request")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, protocol.MaxTextFileBytes+1))
	defer clear(body)
	if err != nil || len(body) > protocol.MaxTextFileBytes || !utf8.Valid(body) {
		return map[string]any{"route": "desktop", "status": resp.StatusCode, "response_retained": false}, false, protocol.Fail("OUTPUT_NOT_RETAINED", "HTTP completed but its response is incomplete, oversized or not UTF-8")
	}
	output := map[string]any{"route": "desktop", "status": resp.StatusCode, "body": string(body)}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return output, false, protocol.Fail("HTTP_STATUS", "HTTP completed with a non-success status. Redirects are not followed")
	}
	return output, false, nil
}

func credentialPostgres(ctx context.Context, p protocol.CredentialUse, secret []byte) (any, bool, error) {
	cfg, err := postgresCredentialConfig(p, secret)
	if err != nil {
		return nil, false, err
	}
	return queryCredentialPostgres(ctx, p, cfg)
}

func postgresCredentialConfig(p protocol.CredentialUse, secret []byte) (*pgx.ConnConfig, error) {
	username, password, err := credentialAuthentication(p, secret)
	if p.Kind != "postgres" || err != nil {
		return nil, protocol.Fail("INVALID_ARGUMENT", "Invalid PostgreSQL authentication credential")
	}
	u, _ := url.Parse(p.URL)
	u.User = url.User(username)
	if u.Port() == "" {
		u.Host = net.JoinHostPort(u.Hostname(), "5432")
	}
	u.RawQuery = url.Values{"sslmode": {"verify-full"}, "sslcert": {""}, "sslkey": {""}, "sslrootcert": {""}, "passfile": {os.DevNull}, "connect_timeout": {"15"}}.Encode()
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		return nil, protocol.Fail("INVALID_ARGUMENT", "Invalid PostgreSQL target or conflicting local PostgreSQL configuration")
	}
	cfg.Password, cfg.Fallbacks, cfg.RuntimeParams = password, nil, map[string]string{"application_name": "WingSH"}
	cfg.ConnectTimeout = 15 * time.Second
	if cfg.TLSConfig == nil {
		return nil, protocol.Fail("INVALID_ARGUMENT", "PostgreSQL requires verified TLS")
	}
	// Do not inherit PGSSLKEY, PGSSLCERT or TLS overrides from Desktop's
	// environment. This adapter authenticates only with the selected vault key.
	cfg.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}
	return cfg, nil
}

func queryCredentialPostgres(ctx context.Context, p protocol.CredentialUse, cfg *pgx.ConnConfig) (output any, uncertain bool, failure error) {
	if err := checkCredentialContext(ctx); err != nil {
		return nil, false, err
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, false, protocol.Fail("DATABASE_AUTH", "PostgreSQL connection, TLS or authentication failed")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn.Close(cleanup)
	}()
	options := pgx.TxOptions{}
	if p.ReadOnly {
		options.AccessMode = pgx.ReadOnly
	}
	tx, err := conn.BeginTx(ctx, options)
	if err != nil {
		return nil, false, protocol.Fail("DATABASE_UNAVAILABLE", "Could not begin PostgreSQL transaction")
	}
	committing, submitted := false, false
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err := tx.Rollback(cleanup)
		if failure != nil && !committing && submitted && err == nil {
			// An acknowledged rollback establishes the local transaction result.
			// SQL functions can still have nontransactional external effects.
			uncertain = false
			output = map[string]any{"route": "desktop", "transaction": "rolled_back", "statement_submitted": true}
		}
	}()
	if err := checkCredentialContext(ctx); err != nil {
		return nil, false, err
	}
	submitted = true
	rows, err := tx.Query(ctx, p.Statement, pgx.QueryExecModeExec)
	if err != nil {
		return nil, true, protocol.Fail("DATABASE_STATEMENT", "PostgreSQL rejected the statement. The transaction was not committed")
	}
	defer rows.Close()
	fields := rows.FieldDescriptions()
	if len(fields) > 100 {
		return nil, true, protocol.Fail("QUOTA_EXCEEDED", "Query has more than 100 columns. Transaction not committed")
	}
	columns := make([]string, len(fields))
	for i, field := range fields {
		columns[i] = field.Name
	}
	values := make([][]any, 0)
	bytesUsed := 0
	for rows.Next() {
		row, err := rows.Values()
		if err != nil {
			return nil, true, protocol.Fail("DATABASE_RESULT", "Could not decode the result. Transaction not committed")
		}
		raw, err := json.Marshal(row)
		if err != nil {
			return nil, true, protocol.Fail("DATABASE_RESULT", "Result cannot be represented as JSON. Transaction not committed")
		}
		bytesUsed += len(raw)
		if len(values) >= 100 || bytesUsed > protocol.MaxTextFileBytes {
			return nil, true, protocol.Fail("QUOTA_EXCEEDED", "Query exceeds 100 rows or 256 KiB. Transaction not committed. Use a bounded query")
		}
		values = append(values, row)
	}
	if rows.Err() != nil {
		return nil, true, protocol.Fail("DATABASE_RESULT", "Query outcome is uncertain. Query the original receipt and verify using an authorized read")
	}
	tag := rows.CommandTag()
	if err := checkCredentialContext(ctx); err != nil {
		return nil, true, err
	}
	committing = true
	if err := tx.Commit(ctx); err != nil {
		return nil, true, protocol.Fail("REMOTE_STATE_UNKNOWN", "PostgreSQL commit receipt unavailable. Never replay the statement to discover its result")
	}
	return map[string]any{"route": "desktop", "transaction": "committed", "command": tag.String(), "rows_affected": tag.RowsAffected(), "columns": columns, "rows": values}, false, nil
}
