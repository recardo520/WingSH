package cli

import (
	"context"
	"fmt"
	"time"

	"wingsh/internal/protocol"
)

func (c *cli) ensureConnection(host, method, key string) (protocol.Connection, error) {
	return c.ensureConnectionFor(host, method, key, 120*time.Second)
}

func (c *cli) ensureConnectionFor(host, method, key string, timeout time.Duration) (protocol.Connection, error) {
	p := protocol.ConnectParams{Host: host, Method: method, IdempotencyKey: key, WorkspaceID: c.workspaceID(), TimeoutMS: timeout.Milliseconds()}
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started := false
	lastWait := ""
	for {
		if ctx.Err() != nil {
			if method == "connections.open" && !c.json {
				fmt.Fprintln(c.errOut, "Connection wait ended without confirming readiness")
				return protocol.Connection{}, exit(124)
			}
			return protocol.Connection{}, protocol.Fail("CONNECT_REQUEST_EXPIRED", "Connection wait ended; operation not submitted and will not resume automatically")
		}
		var result protocol.ConnectRequestResult
		if err := c.call("connections.ensure", p, &result, 10*time.Second); err != nil {
			return protocol.Connection{}, err
		}
		if !started {
			p.RequestID = result.Request.RequestID
			p.ResumeToken = result.ResumeToken
			started = true
			c.connectRequest = &p
		}
		if result.Error != nil {
			return protocol.Connection{}, result.Error
		}
		if result.Connection != nil {
			conn := *result.Connection
			if conn.HostID != host || conn.ID == "" {
				return protocol.Connection{}, protocol.Fail("PROTOCOL_MISMATCH", "Connection preparation receipt does not match the host")
			}
			if conn.State == "ready" {
				if method == "connections.open" {
					c.connectRequest = nil
				}
				return conn, nil
			}
			if conn.State == "failed" || conn.State == "closed" {
				if conn.Error != nil {
					return conn, conn.Error
				}
				if method == "connections.open" && !c.json {
					fmt.Fprintln(c.errOut, "Connection failed; check Desktop")
					return conn, exit(4)
				}
				return conn, protocol.Fail("CONNECTION_UNAVAILABLE", "Connection failed; check Desktop before continuing with the original idempotency key")
			}
		}
		wait := ""
		switch {
		case result.Request.State == "pending":
			wait = "wait_for=connection_approval Review the connection in WingSH Desktop"
		case result.Connection != nil && result.Connection.State == "awaiting_user_action":
			wait = "wait_for=connection_auth Complete trust verification or authentication in WingSH Desktop"
		}
		if wait != "" && wait != lastWait {
			message := "connect_request_id=" + p.RequestID + " " + wait
			if c.connectionProgress != nil {
				c.connectionProgress(message)
			} else {
				fmt.Fprintln(c.errOut, message)
			}
		}
		lastWait = wait
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
}
func (c *cli) cancelPreparedConnection() {
	if c.connectRequest == nil {
		return
	}
	cleanup := *c
	cleanup.ctx = context.Background()
	if err := cleanup.call("connections.cancel_request", *c.connectRequest, nil, 2*time.Second); err != nil {
		fmt.Fprintln(c.errOut, "Failed to clean up connection wait; request will expire: "+err.Error())
	}
	c.connectRequest = nil
}

// Resume by immutable key before preparing another connection. The core still
// compares the submitted execution digest; this only avoids unnecessary dialing.
func (c *cli) priorConnection(key, target, selected string) (protocol.Connection, bool, error) {
	if key == "" {
		return protocol.Connection{}, false, nil
	}
	if err := c.ensureWorkspace(); err != nil {
		return protocol.Connection{}, false, err
	}
	host := ""
	target = contextValue(target, target != "", "WINGSH_HOST", "")
	if target != "" {
		h, err := c.resolveHost(target)
		if err != nil {
			return protocol.Connection{}, false, err
		}
		host = h.ID
	}
	var page protocol.Page[protocol.Job]
	if err := c.call("jobs.list", protocol.ListParams{IdempotencyKey: key, HostID: host, WorkspaceID: c.workspaceID(), Limit: 1}, &page, 10*time.Second); err != nil {
		return protocol.Connection{}, false, err
	}
	if len(page.Items) == 0 {
		return protocol.Connection{}, false, nil
	}
	j := page.Items[0]
	if err := c.checkHostScope(j.HostID); err != nil {
		return protocol.Connection{}, false, err
	}
	if host != "" && j.HostID != host {
		return protocol.Connection{}, false, invalid("Selected host does not match the original job")
	}
	if selected != "" && selected != j.ConnectionID {
		var v protocol.Connection
		if err := c.call("connections.status", protocol.ListParams{ID: selected}, &v, 10*time.Second); err != nil {
			return protocol.Connection{}, false, err
		}
		if err := c.checkHostScope(v.HostID); err != nil {
			return protocol.Connection{}, false, err
		}
		if v.ID != selected {
			return protocol.Connection{}, false, protocol.Fail("PROTOCOL_MISMATCH", "Connection receipt does not match the requested ID")
		}
		if v.HostID != j.HostID {
			return protocol.Connection{}, false, invalid("Explicit connection and original job belong to different hosts")
		}
	}
	return protocol.Connection{ID: j.ConnectionID, HostID: j.HostID}, true, nil
}
