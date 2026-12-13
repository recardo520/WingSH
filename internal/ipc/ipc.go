package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/workspacepath"
)

func DataDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "WingSH"), nil
}

var ErrAlreadyRunning = errors.New("WingSH 桌面核心已运行")

type Handler interface {
	RPC(context.Context, protocol.Request) protocol.Response
}
type Server struct {
	http     *http.Server
	listener net.Listener
	stop     func() error
	unlock   func() error
}

func Start(dir string, core Handler) (*Server, error) {
	listener, unlock, err := listen(dir)
	if err != nil {
		return nil, err
	}
	listener = &boundedListener{Listener: listener, slots: make(chan struct{}, 192)}
	limits := newAdmission()
	server := &Server{listener: listener, unlock: sync.OnceValue(unlock)}
	served := make(chan struct{})
	base, cancel := context.WithCancel(context.Background())
	server.stop = sync.OnceValue(func() error {
		cancel()
		// Serve may not have registered its listener when startup fails.
		defer func() { <-served }()
		ctx, done := context.WithTimeout(context.Background(), 3*time.Second)
		defer done()
		if err := server.http.Shutdown(ctx); err != nil {
			return errors.Join(err, server.http.Close())
		}
		return nil
	})
	server.http = &http.Server{BaseContext: func(net.Listener) context.Context { return base }, ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
		peer := conn.(*admittedConn)
		return workspacepath.WithDirectoryVerifier(ctx, peer.directory)
	}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "POST" || r.URL.Path != "/rpc" || r.Header.Get("Origin") != "" {
			http.Error(w, "请求不被允许", http.StatusForbidden)
			return
		}
		busy := func(id string) {
			e := protocol.Fail("BUSY", "本地核心请求已达并发或内存预算，请稍后按原幂等键查询或重试")
			e.Retryable = true
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(protocol.Response{ProtocolVersion: protocol.Version, RequestID: id, Error: e})
		}
		decodeGate := limits.decoders
		controlHint := false
		switch r.Header.Get("X-WingSH-Method") {
		case "jobs.cancel", "terminals.close", "terminals.cancel_attach", "connections.cancel_request":
			controlHint = true
			decodeGate = limits.cancelDecoders
		case "status", "jobs.status", "connections.status":
			controlHint = true
			decodeGate = limits.controlDecoders
		}
		if !enter(decodeGate) {
			busy(r.Header.Get("X-WingSH-Request-ID"))
			return
		}
		decoding := true
		defer func() {
			if decoding {
				<-decodeGate
			}
		}()
		length := r.ContentLength
		if length > protocol.MaxRequestBytes {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_ = json.NewEncoder(w).Encode(protocol.Response{ProtocolVersion: protocol.Version, RequestID: r.Header.Get("X-WingSH-Request-ID"), Error: protocol.Fail("INVALID_ARGUMENT", "IPC 请求超过 6 MiB")})
			return
		}
		requestLimit := int64(protocol.MaxRequestBytes)
		budget := &limits.bytes
		totalBudget := int64(64 << 20)
		if controlHint {
			requestLimit = 16 << 10
			budget = &limits.controlBytes
			totalBudget = 1 << 20
		}
		if length < 0 {
			length = requestLimit
		}
		if length > requestLimit {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_ = json.NewEncoder(w).Encode(protocol.Response{ProtocolVersion: protocol.Version, RequestID: r.Header.Get("X-WingSH-Request-ID"), Error: protocol.Fail("INVALID_ARGUMENT", "控制请求超过 16 KiB")})
			return
		}
		reservation := max(int64(16<<10), 3*length)
		if !reserveBytes(budget, reservation, totalBudget) {
			busy(r.Header.Get("X-WingSH-Request-ID"))
			return
		}
		defer budget.Add(-reservation)
		r.Body = http.MaxBytesReader(w, r.Body, requestLimit)
		defer r.Body.Close()
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var req protocol.Request
		if err := decoder.Decode(&req); err != nil {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(protocol.Response{ProtocolVersion: protocol.Version, RequestID: req.RequestID, Error: protocol.Fail("INVALID_ARGUMENT", "IPC 请求过大或格式无效")})
			return
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			http.Error(w, "请求只能包含一个 JSON 对象", 400)
			return
		}
		if hinted := r.Header.Get("X-WingSH-Method"); hinted != "" && hinted != req.Method {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(protocol.Response{ProtocolVersion: protocol.Version, RequestID: req.RequestID, Error: protocol.Fail("INVALID_ARGUMENT", "IPC 方法提示与正文不一致")})
			return
		}
		<-decodeGate
		decoding = false
		gate := limits.gate(req.Method)
		if !enter(gate) {
			busy(req.RequestID)
			return
		}
		defer func() { <-gate }()
		response := core.RPC(r.Context(), req)
		if err := json.NewEncoder(w).Encode(response); err != nil {
			return
		}
	}), ReadTimeout: 10 * time.Second, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 130*time.Second + protocol.PrivacyReadTimeout, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	go func() {
		defer close(served)
		err := server.http.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "本地 IPC 停止:", err)
		}
	}()
	return server, nil
}

// Stop drains the transport without surrendering ownership of the data directory.
// A forced HTTP close does not join handlers; Core also tracks admitted requests.
func (s *Server) Stop() error { return s.stop() }

// Close releases the instance lock. The desktop calls it only after closing storage.
func (s *Server) Close() error { return errors.Join(s.Stop(), s.unlock()) }

func Call(ctx context.Context, dir string, req protocol.Request) protocol.Response {
	failure := func(code, msg string) protocol.Response {
		return protocol.Response{ProtocolVersion: protocol.Version, RequestID: req.RequestID, Error: protocol.Fail(code, msg)}
	}
	submissionUnknown := func() protocol.Response {
		r := failure("SUBMISSION_UNKNOWN", "提交结果未知，请按原幂等键查询 jobs 或上传状态，不能换键重放")
		r.Error.Details["idempotency_lookup_required"] = true
		var p protocol.StartParams
		if json.Unmarshal(req.Params, &p) == nil {
			r.Error.Details["idempotency_key"] = p.IdempotencyKey
		}
		return r
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return failure("INVALID_ARGUMENT", err.Error())
	}
	if len(raw) > protocol.MaxRequestBytes {
		return failure("INVALID_ARGUMENT", "序列化后的 IPC 请求超过 6 MiB 上限")
	}
	conn, err := dial(ctx, dir)
	if err != nil {
		code := "CONNECTION_UNAVAILABLE"
		if errors.Is(err, os.ErrNotExist) {
			code = "APP_NOT_RUNNING"
		} else if running, known := appRunning(dir); known && !running {
			code = "APP_NOT_RUNNING"
		}
		return failure(code, "无法连接本地 IPC: "+err.Error())
	}
	used := false
	transport := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		if used {
			return nil, errors.New("IPC 连接不可重试")
		}
		used = true
		return conn, nil
	}, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	defer conn.Close()
	request, err := http.NewRequestWithContext(ctx, "POST", "http://wingsh/rpc", strings.NewReader(string(raw)))
	if err != nil {
		return failure("INVALID_ARGUMENT", err.Error())
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-WingSH-Request-ID", req.RequestID)
	request.Header.Set("X-WingSH-Method", req.Method)
	response, err := (&http.Client{Transport: transport}).Do(request)
	if err != nil {
		if protocol.IsSubmission(req.Method) {
			return submissionUnknown()
		}
		return failure("CONNECTION_UNAVAILABLE", err.Error())
	}
	defer response.Body.Close()
	var result protocol.Response
	if err = json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&result); err != nil {
		if protocol.IsSubmission(req.Method) {
			return submissionUnknown()
		}
		return failure("PROTOCOL_MISMATCH", "无法读取 IPC 响应: "+err.Error())
	}
	if result.RequestID != req.RequestID || strings.Split(result.ProtocolVersion, ".")[0] != "1" {
		if protocol.IsSubmission(req.Method) {
			return submissionUnknown()
		}
		return failure("PROTOCOL_MISMATCH", "IPC 响应身份/协议不匹配")
	}
	return result
}
