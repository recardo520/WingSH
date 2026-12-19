package kube

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"net/url"
	"strings"
	"time"
	"wingsh/internal/protocol"
)

func podPath(q protocol.KubeQuery) string {
	return "/api/v1/namespaces/" + q.Namespace + "/pods/" + q.Pod
}

func Instance(ctx context.Context, s Snapshot, q protocol.KubeQuery) (string, error) {
	if !Label(q.Namespace) || !ValidResourceName(q.Pod) || !Label(q.Container) {
		return "", protocol.Fail("INVALID_ARGUMENT", "Expected pod and container")
	}
	v, err := fetch(ctx, s, podPath(q), q.Namespace, q.Pod)
	if err != nil {
		return "", err
	}
	for _, ct := range v.Status.ContainerStatuses {
		if ct.Name == q.Container && ct.State.Running != nil && ct.ContainerID != "" {
			return fmt.Sprintf("%s @ %x", v.Metadata.UID, sha256.Sum256([]byte(ct.ContainerID))), nil
		}
	}
	return "", protocol.Fail("KUBE_INCOMPLETE", "Running container instance required")
}

type Stream struct {
	logs io.ReadCloser
	ws   *websocket.Conn
}

func OpenStream(ctx context.Context, s Snapshot, q protocol.KubeQuery, identity string) (*Stream, error) {
	current, err := Instance(ctx, s, q)
	if err != nil {
		return nil, err
	}
	if current != identity {
		return nil, protocol.Fail("CONFIG_CONFLICT", "Container instance changed")
	}
	st := &Stream{}
	path := podPath(q)
	switch q.Resource {
	case "follow":
		resp, err := request(ctx, s, "GET", path+"/log?follow=true&sinceSeconds=3600&tailLines=100&container="+url.QueryEscape(q.Container), nil)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return nil, protocol.Fail("KUBE_UNAVAILABLE", "Log stream refused")
		}
		st.logs = resp.Body
	case "terminal":
		client, h, err := clientFor(s)
		if err != nil {
			return nil, err
		}
		u := "wss://" + strings.TrimPrefix(s.Server, "https://") + path + "/exec?stdin=true&stdout=true&tty=true&command=%2Fbin%2Fsh&container=" + url.QueryEscape(q.Container)
		const version = "v5.channel.k8s.io"
		dial, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		ws, _, err := websocket.Dial(dial, u, &websocket.DialOptions{HTTPClient: client, HTTPHeader: h, Subprotocols: []string{version}})
		if err != nil {
			return nil, protocol.Fail("KUBE_UNAVAILABLE", "Pod exec requires an authorized WebSocket v5 endpoint and /bin/sh")
		}
		ws.SetReadLimit(128 << 10)
		if ws.Subprotocol() != version || ws.Write(dial, websocket.MessageBinary, append([]byte{4}, []byte(`{"Width":100,"Height":30}`)...)) != nil {
			ws.CloseNow()
			return nil, protocol.Fail("KUBE_UNAVAILABLE", "Unsupported Pod exec protocol")
		}
		st.ws = ws
	default:
		return nil, protocol.Fail("INVALID_ARGUMENT", "Unsupported stream")
	}
	// The exec and log subresources address pods by name. Do not publish
	// anything or allow stdin until the instance is checked again.
	current, err = Instance(ctx, s, q)
	if err != nil || current != identity {
		st.Close()
		return nil, protocol.Fail("CONFIG_CONFLICT", "Container changed during open")
	}
	return st, nil
}
func (st *Stream) Close() {
	if st.logs != nil {
		st.logs.Close()
	} else {
		st.ws.CloseNow()
	}
}
func (st *Stream) Resize(ctx context.Context, columns, rows int) error {
	if st.ws == nil {
		return protocol.Fail("PERMISSION_DENIED", "Not a terminal")
	}
	deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	data := fmt.Appendf([]byte{4}, `{"Width":%d,"Height":%d}`, columns, rows)
	if err := st.ws.Write(deadline, websocket.MessageBinary, data); err != nil {
		return protocol.Fail("KUBE_UNAVAILABLE", "Terminal resize failed; session closed")
	}
	return nil
}
func (st *Stream) Input(ctx context.Context, input string) error {
	if st.ws == nil {
		return protocol.Fail("PERMISSION_DENIED", "No terminal input")
	}
	deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := st.ws.Write(deadline, websocket.MessageBinary, append([]byte{0}, input...)); err != nil {
		return protocol.Fail("KUBE_UNAVAILABLE", "Input delivery unknown; do not resend")
	}
	return nil
}
func (st *Stream) Pump(ctx context.Context, consume func([]byte) error) error {
	if st.logs != nil {
		_, err := io.CopyBuffer(consumer(consume), st.logs, make([]byte, 16384))
		return err
	}
	for {
		typ, b, err := st.ws.Read(ctx)
		if err != nil || typ != websocket.MessageBinary || len(b) == 0 {
			return io.ErrUnexpectedEOF
		}
		switch b[0] {
		case 1:
			if err = consume(b[1:]); err != nil {
				return err
			}
		case 3:
			var status struct{ Status string }
			if json.Unmarshal(b[1:], &status) == nil && status.Status == "Success" {
				return nil
			}
			return io.ErrUnexpectedEOF
		case 255: // v5 stream close; wait for the actual remote status.
		default:
			return io.ErrUnexpectedEOF
		}
	}
}

type consumer func([]byte) error

func (f consumer) Write(b []byte) (int, error) {
	if err := f(b); err != nil {
		return 0, err
	}
	return len(b), nil
}
