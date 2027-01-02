package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	"wingsh/internal/protocol"
)

type echo struct{}

func TestMissingEndpointReportsApplicationNotRunning(t *testing.T) {
	dir, err := os.MkdirTemp("", "sd-missing-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	r := Call(context.Background(), dir, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "missing", Method: "status"})
	if r.Error == nil || r.Error.Code != "APP_NOT_RUNNING" {
		t.Fatalf("missing endpoint misclassified: %+v", r)
	}
}

func (echo) RPC(_ context.Context, r protocol.Request) protocol.Response {
	return protocol.Response{ProtocolVersion: protocol.Version, RequestID: r.RequestID, OK: true, Data: map[string]string{"method": r.Method}}
}

type blockedRequests struct {
	entered chan struct{}
	release chan struct{}
	method  string
}

func (h blockedRequests) RPC(ctx context.Context, r protocol.Request) protocol.Response {
	if r.Method == h.method {
		h.entered <- struct{}{}
		select {
		case <-h.release:
		case <-ctx.Done():
		}
	}
	return protocol.Response{ProtocolVersion: protocol.Version, RequestID: r.RequestID, OK: true}
}
func TestWaiterAdmissionPreservesControlCapacity(t *testing.T) {
	dir, err := os.MkdirTemp("", "sd-admission-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	h := blockedRequests{entered: make(chan struct{}, 64), release: make(chan struct{}), method: "jobs.wait"}
	s, err := Start(dir, h)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan protocol.Response, 64)
	defer func() {
		close(h.release)
		for i := 0; i < 64; i++ {
			<-done
		}
	}()
	for i := 0; i < 64; i++ {
		go func() {
			done <- Call(ctx, dir, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "wait", Method: "jobs.wait"})
		}()
	}
	for i := 0; i < 64; i++ {
		select {
		case <-h.entered:
		case <-ctx.Done():
			t.Fatal("waiter admission stalled")
		}
	}
	request := protocol.Request{ProtocolVersion: protocol.Version, RequestID: "excess", Method: "jobs.wait"}
	r := Call(ctx, dir, request)
	if r.Error == nil || r.Error.Code != "BUSY" || !r.Error.Retryable || protocol.ExitCode(r) != 10 {
		t.Fatalf("overload misreported: %+v", r)
	}
	request.Method = "jobs.cancel"
	if r = Call(ctx, dir, request); !r.OK {
		t.Fatalf("waiters exhausted control capacity: %+v", r)
	}
}

func TestBodyBudgetIsBoundedBeforeDecode(t *testing.T) {
	a := newAdmission()
	if !a.reserve(64<<20) || a.reserve(1) {
		t.Fatal("body budget exceeded")
	}
	a.bytes.Add(-(64 << 20))
	if !a.reserve(1) {
		t.Fatal("released budget unavailable")
	}
}

func TestBlockedStatusRequestsCannotConsumeCancellationSlots(t *testing.T) {
	dir, err := os.MkdirTemp("", "sd-control-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	h := blockedRequests{entered: make(chan struct{}, 16), release: make(chan struct{}), method: "jobs.status"}
	s, err := Start(dir, h)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan protocol.Response, 16)
	defer func() {
		close(h.release)
		for i := 0; i < 16; i++ {
			<-done
		}
	}()
	for i := 0; i < 16; i++ {
		go func() {
			done <- Call(ctx, dir, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "blocked-status", Method: "jobs.status"})
		}()
	}
	for i := 0; i < 16; i++ {
		select {
		case <-h.entered:
		case <-ctx.Done():
			t.Fatal("status requests never entered")
		}
	}
	r := Call(ctx, dir, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "cancel", Method: "jobs.cancel"})
	if !r.OK {
		t.Fatalf("blocked status requests starved cancellation: %+v", r)
	}
}
func TestPrivateIPCAndSingleInstance(t *testing.T) {
	dir, err := os.MkdirTemp("", "sd-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	s, err := Start(dir, echo{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if other, e := Start(dir, echo{}); e == nil {
		other.Close()
		t.Fatal("second instance acquired same lock")
	} else if !errors.Is(e, ErrAlreadyRunning) {
		t.Fatalf("wrong duplicate-instance error: %v", e)
	}
	req := protocol.Request{ProtocolVersion: protocol.Version, RequestID: "req", Method: "status", Params: json.RawMessage(`{}`)}
	result := Call(context.Background(), dir, req)
	if !result.OK {
		t.Fatalf("first instance broken by second: %+v", result.Error)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("directory permissions: %v %v", info, err)
		}
	}
}

type wrongIdentity struct{}

func (wrongIdentity) RPC(_ context.Context, r protocol.Request) protocol.Response {
	return protocol.Response{ProtocolVersion: protocol.Version, RequestID: "different-id", OK: true}
}

type wrongProtocol struct{}

func (wrongProtocol) RPC(_ context.Context, r protocol.Request) protocol.Response {
	return protocol.Response{ProtocolVersion: "1.1", RequestID: r.RequestID, OK: true}
}

func TestRejectsDifferentResponseProtocol(t *testing.T) {
	dir, err := os.MkdirTemp("", "wingsh-protocol-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	s, err := Start(dir, wrongProtocol{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for method, code := range map[string]string{"status": "PROTOCOL_MISMATCH", "jobs.start": "SUBMISSION_UNKNOWN"} {
		response := Call(context.Background(), dir, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "protocol-check", Method: method, Params: json.RawMessage(`{"idempotency_key":"original-key"}`)})
		if response.OK || response.Error == nil || response.Error.Code != code {
			t.Fatal("accepted mismatched response", method, response)
		}
		if method == "jobs.start" && response.Error.Details["idempotency_key"] != "original-key" {
			t.Fatal("lost original write key", response.Error)
		}
	}
}

func TestUncertainSubmissionPreservesLookupKey(t *testing.T) {
	dir, err := os.MkdirTemp("", "sd-identity-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	s, err := Start(dir, wrongIdentity{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, method := range []string{"jobs.start", "file.change.create", "file.rollback", "file.upload.commit"} {
		req := protocol.Request{ProtocolVersion: protocol.Version, RequestID: "req", Method: method, Params: json.RawMessage(`{"idempotency_key":"lookup-me"}`)}
		response := Call(context.Background(), dir, req)
		if response.OK || response.Error.Code != "SUBMISSION_UNKNOWN" || response.Error.Details["idempotency_key"] != "lookup-me" {
			t.Fatalf("%s uncertain submission %+v", method, response)
		}
	}

}

func TestStaleUnixSocketDistinguishesAppNotRunningFromRunningLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test")
	}
	dir, err := os.MkdirTemp("", "sd-stale-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	// Create a stale socket file with no process holding instance.lock.
	if err := os.WriteFile(dir+"/control.sock", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/instance.lock", nil, 0600); err != nil {
		t.Fatal(err)
	}
	req := protocol.Request{ProtocolVersion: protocol.Version, RequestID: "stale", Method: "status"}
	r := Call(context.Background(), dir, req)
	if r.Error == nil || r.Error.Code != "APP_NOT_RUNNING" {
		t.Fatalf("stale socket without lock misclassified: %+v", r)
	}
	s, err := Start(dir, echo{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if running, known := appRunning(dir); !known || !running {
		t.Fatalf("live lock not detected: running=%v known=%v", running, known)
	}
}

func TestStopDrainsRequestsWithoutReleasingLock(t *testing.T) {
	dir, err := os.MkdirTemp("", "ws-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	h := blockedRequests{entered: make(chan struct{}), release: make(chan struct{}), method: "jobs.wait"}
	s, err := Start(dir, h)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	defer close(h.release)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan protocol.Response, 1)
	go func() {
		done <- Call(ctx, dir, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "wait", Method: h.method})
	}()
	select {
	case <-h.entered:
	case <-ctx.Done():
		t.Fatal("request never entered")
	}
	if err = s.Stop(); err != nil {
		t.Fatal(err)
	}
	if response := <-done; !response.OK {
		t.Fatal("did not drain request", response.Error)
	}
	if next, e := Start(dir, echo{}); !errors.Is(e, ErrAlreadyRunning) {
		if next != nil {
			next.Close()
		}
		t.Fatal("Stop released instance lock", e)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := Start(dir, echo{})
	if err != nil {
		t.Fatal(err)
	}
	if err = next.Close(); err != nil {
		t.Fatal(err)
	}
}
