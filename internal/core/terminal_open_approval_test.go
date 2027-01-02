package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

func TestTerminalOpenConfirmationDispatchAndRevocation(t *testing.T) {
	for _, decision := range []string{"allow", "reject", "expired", "revoked", "changed_target"} {
		t.Run(decision, func(t *testing.T) {
			peer, _, requests := stalledSessionServer(t)
			c := securityCore(t)
			in := HostInput{Name: "terminal-review", Address: peer.Address, Port: peer.Port, User: peer.User, Policy: "confirm"}
			h, err := c.SaveHost(in)
			if err != nil {
				t.Fatal(err)
			}
			in.ID, h.TrustedKey = h.ID, peer.TrustedKey
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			remote, err := sshconn.DialWithOptions(ctx, h, sshconn.AuthOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { remote.Close() })
			c.mu.Lock()
			c.hostState.hosts[h.ID] = h
			c.connectionState.connections["conn-review"] = &liveConnection{conn: remote, view: protocol.Connection{ID: "conn-review", HostID: h.ID, State: "ready"}, cancel: func() {}}
			c.mu.Unlock()
			v, err := c.TerminalOpen(protocol.TerminalParams{ConnectionID: "conn-review", SessionID: "review-session", SessionToken: strings.Repeat("a", 64), Caller: "codex"}, false)
			if err != nil || v.State != "pending_approval" || v.AIAuthorized {
				t.Fatalf("terminal started before approval: %+v %v", v, err)
			}
			select {
			case request := <-requests:
				t.Fatalf("unapproved SSH dispatch: %s", request)
			case <-time.After(120 * time.Millisecond):
			}
			c.mu.Lock()
			r := c.terminalState.terminals[v.ID].openRequest
			if decision == "expired" {
				r.view.ExpiresAt = time.Now().Add(-time.Second)
			}
			c.mu.Unlock()
			if decision == "revoked" || decision == "changed_target" {
				if decision == "revoked" {
					in.Policy = "deny"
				} else {
					in.Name = "changed-after-review"
				}
				if _, err := c.SaveHost(in); err != nil {
					t.Fatal(err)
				}
			}
			responseDecision := "allow"
			if decision == "reject" {
				responseDecision = "reject"
			}
			result, err := c.RespondTerminalRequest(r.view.RequestID, responseDecision)
			if decision == "allow" {
				if err != nil || result.Error != nil || result.Request.State != "approved" || result.Terminal.InputLease != "" {
					t.Fatalf("approval failed or exposed private lease: %+v %v", result, err)
				}
				select {
				case request := <-requests:
					if request != "shell" {
						t.Fatal(request)
					}
				case <-ctx.Done():
					t.Fatal("approved terminal did not dispatch")
				}
				history, err := c.db.TerminalSession(ctx, v.ID)
				if err != nil || !history.Terminal.AIAuthorized || history.Terminal.State != "opening" {
					t.Fatalf("approval not persisted before dispatch: %+v %v", history, err)
				}
				return
			}
			if decision == "reject" {
				if err != nil || result.Request.State != "rejected" || result.Error == nil || result.Error.Code != "PERMISSION_DENIED" {
					t.Fatalf("rejection failed: %+v %v", result, err)
				}
			} else if err == nil || asError(err).Code != "TERMINAL_ATTACH_EXPIRED" {
				t.Fatalf("invalidated request approved: %+v %v", result, err)
			}
			for {
				c.mu.Lock()
				state, changed := c.terminalState.terminals[v.ID].view.State, c.changed
				c.mu.Unlock()
				if state == "closed" {
					break
				}
				select {
				case request := <-requests:
					t.Fatalf("invalidated terminal dispatched %s", request)
				case <-changed:
				case <-ctx.Done():
					t.Fatal("invalidated terminal did not close")
				}
			}
			select {
			case request := <-requests:
				t.Fatalf("invalidated terminal dispatched %s", request)
			default:
			}
		})
	}
}
