package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"wingsh/internal/core"
	"wingsh/internal/credential"
	"wingsh/internal/ipc"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func TestActivationBeforeCoreStartupIsBufferedAndBounded(t *testing.T) {
	s := &startupRPC{activate: make(chan struct{}, 1)}
	req := protocol.Request{ProtocolVersion: protocol.Version, RequestID: "activate", Caller: "desktop", Method: "app.activate"}
	for range 2 {
		if r := s.RPC(context.Background(), req); !r.OK {
			t.Fatalf("activation: %+v", r)
		}
	}
	select {
	case <-s.activate:
	default:
		t.Fatal("lost activation while core was starting")
	}
	req.ProtocolVersion = "2.0"
	if r := s.RPC(context.Background(), req); r.OK {
		t.Fatal("accepted incompatible activation protocol")
	}
	select {
	case <-s.activate:
		t.Fatal("incompatible request activated window")
	default:
	}
}

func TestShutdownKeepsInstanceUntilRequestsAndStorageClose(t *testing.T) {
	dir, err := os.MkdirTemp("", "ws-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	start := func() *ipc.Server {
		s, err := ipc.Start(dir, &startupRPC{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	// Initialization can fail before either storage or Core exists.
	partial := &desktopLifetime{server: start()}
	if err := partial.shutdown(); err != nil {
		t.Fatal(err)
	}
	l := &desktopLifetime{server: start()}
	defer l.shutdown()
	cipher, err := credential.Cipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	l.db, err = store.Open(dir, cipher)
	if err != nil {
		t.Fatal(err)
	}
	l.core, err = core.New(l.db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "shutdown", HostID: "h", IdempotencyKey: "shutdown-key", State: "running", Started: true, CreatedAt: time.Now()}
	if _, _, err = l.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	release, ok := l.core.BeginRequest()
	if !ok {
		t.Fatal("request rejected")
	}
	// The main thread must return from the quit hook before it can finish
	// delivering the outstanding response and release the request below.
	quit := make(chan struct{})
	requestQuit := func() { close(quit) }
	changed := l.core.Changed()
	l.beginQuit(requestQuit)
	l.beginQuit(requestQuit)
	if !l.stopping.Load() || l.drained.Load() {
		t.Error("quit must stop admission without waiting for the response")
	}
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		release()
		t.Fatal("shutdown did not start")
	}
	if done, admitted := l.core.BeginRequest(); admitted {
		done()
		t.Error("admitted a new request during shutdown")
	}
	if s, err := ipc.Start(dir, &startupRPC{}); !errors.Is(err, ipc.ErrAlreadyRunning) {
		if s != nil {
			s.Close()
		}
		t.Errorf("lost lock while request active: %v", err)
	}
	if got, err := l.db.Job(j.ID); err != nil || got.State != "running" {
		t.Error("recovered job under active request", got, err)
	}
	j.State = "succeeded"
	if err = l.db.SaveJob(j, "finished", nil); err != nil {
		t.Error("request could not commit during drain", err)
	}
	release()
	select {
	case <-quit:
	case <-time.After(5 * time.Second):
		t.Fatal("native quit was not requested after the response finished")
	}
	if !l.drained.Load() {
		t.Fatal("native quit requested before drain completed")
	}
	if s, err := ipc.Start(dir, &startupRPC{}); !errors.Is(err, ipc.ErrAlreadyRunning) {
		if s != nil {
			s.Close()
		}
		t.Fatalf("lost lock before native shutdown: %v", err)
	}
	if err = l.shutdown(); err != nil {
		t.Fatal(err)
	}
	if _, err = l.db.Hosts(); err == nil {
		t.Fatal("storage still open")
	}
	next := &desktopLifetime{server: start()}
	defer next.shutdown()
	next.db, err = store.Open(dir, cipher)
	if err != nil {
		t.Fatal(err)
	}
	next.core, err = core.New(next.db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := next.db.ByKey(j.IdempotencyKey); err != nil || got.State != "succeeded" || got.ID != j.ID {
		t.Fatal("recovery overwrote final commit", got, err)
	}
}
