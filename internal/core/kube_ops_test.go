package core

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"github.com/coder/websocket"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"wingsh/internal/kube"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

const fixtureBearer = "fixture-stream-private-token"

func clusterFixture(t *testing.T, h http.HandlerFunc) (*Core, protocol.KubeBinding, string) {
	t.Helper()
	server := httptest.NewTLSServer(h)
	t.Cleanup(server.Close)
	c := securityCore(t)
	dir := t.TempDir()
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "ops", LocalPath: dir})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("c", 64)
	if r := accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: dir}); !r.OK {
		t.Fatal(r.Error)
	}
	ca := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	path := filepath.Join(dir, "config")
	data := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: fixture
  cluster: {server: "%s", certificate-authority-data: "%s"}
users:
- name: demo
  user: {token: "%s"}
contexts:
- name: demo
  context: {cluster: fixture, user: demo}
`, server.URL, ca, fixtureBearer)
	if err = os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := c.PreviewKube(protocol.KubeSource{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.ImportKube(protocol.KubeSource{Path: path}, p.Digest, protocol.KubeBinding{WorkspaceID: w.ID, Namespaces: []string{"shop"}, Context: "demo", LogPolicy: "auto", ReadPolicy: "deny", ScalePolicy: "confirm", TerminalPolicy: "confirm", MutationPolicy: "deny"})
	if err != nil {
		t.Fatal(err)
	}
	return c, b, token
}
func reviewCluster(t *testing.T, c *Core, token, method, action string, params any, allow bool) protocol.Response {
	t.Helper()
	done := make(chan protocol.Response, 1)
	go func() { done <- accessRPC(c, token, method, params) }()
	timeout := time.After(5 * time.Second)
	for {
		changed := c.Changed()
		snapshot, err := c.SnapshotDomains(SnapshotDomains{Workspaces: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(snapshot.PendingKube) > 0 {
			v := snapshot.PendingKube[0]
			if v.Action != action || v.Identity == "" || v.Caller != "codex" || v.Session == "" {
				t.Fatalf("incomplete review %+v", v)
			}
			if action == "scale" && (v.Before != 2 || v.Desired != 3 || v.Deployment != "web") {
				t.Fatal(v)
			}
			if err = c.RespondKube(v.ID, allow); err != nil {
				t.Fatal(err)
			}
			select {
			case r := <-done:
				return r
			case <-timeout:
				t.Fatal("operation stalled")
			}
		}
		select {
		case <-changed:
		case v := <-done:
			t.Fatal("no review", v.Error)
		case <-timeout:
			t.Fatal("missing review")
		}
	}
}

func TestKubeScaleWorkflow(t *testing.T) {
	var puts, dry atomic.Int32
	var mode atomic.Int32
	c, b, token := clusterFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/apis/apps/v1/namespaces/shop/deployments/web" {
			n := 2
			if mode.Load() == 1 && puts.Load() > 0 {
				n = 3
			}
			fmt.Fprintf(w, `{"metadata":{"name":"web","namespace":"shop","uid":"uid-web","resourceVersion":"17","generation":2},"spec":{"replicas":%d},"status":{"readyReplicas":2,"replicas":2,"observedGeneration":1}}`, n)
			return
		}
		if r.Method != "PUT" || r.URL.Path != "/apis/apps/v1/namespaces/shop/deployments/web/scale" {
			t.Error("invalid target")
			w.WriteHeader(400)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		for _, field := range []string{`"uid":"uid-web"`, `"resourceVersion":"17"`, `"replicas":3`} {
			if !strings.Contains(string(raw), field) {
				t.Error("missing precondition", field)
			}
		}
		if r.URL.Query().Get("dryRun") == "All" {
			dry.Add(1)
		} else {
			puts.Add(1)
			switch mode.Load() {
			case 2:
				w.WriteHeader(409)
				return
			case 3:
				panic(http.ErrAbortHandler)
			}
		}
		w.Write(raw)
	})
	n := 3
	p := protocol.KubeScaleRequest{ClusterID: b.ID, Namespace: "shop", Deployment: "web", Replicas: &n, Key: "first"}
	manual := p
	manual.Key, manual.WorkspaceID = "manual", b.WorkspaceID
	if _, err := c.ScaleKube(manual, "stale"); err == nil || puts.Load() != 0 || dry.Load() != 0 {
		t.Fatal("desktop overwrote stale target")
	}
	if r := reviewCluster(t, c, token, "k8s.scale", "scale", p, false); r.OK || puts.Load() != 0 || dry.Load() != 1 || r.Error.Details["scale_state"] != "rejected" {
		t.Fatal("rejection wrote", r)
	}
	for i, state := range []string{"written", "conflict", "unknown"} {
		mode.Store(int32(i + 1))
		p.Key = state
		r := reviewCluster(t, c, token, "k8s.scale", "scale", p, true)
		if r.OK == (state == "conflict") {
			t.Fatal(state, r.Error)
		}
		status := accessRPC(c, token, "k8s.receipt", map[string]string{"key": p.Key})
		if !status.OK {
			t.Fatal(status.Error)
		}
		v := status.Data.(protocol.KubeScale)
		if v.State != state || v.Converged || state == "written" && (v.Ready == nil || *v.Ready != 2 || v.Readback != "progressing") {
			t.Fatal(v)
		}
		again := accessRPC(c, token, "k8s.scale", p)
		if !again.OK || again.Data.(protocol.KubeScale).State != state || int(puts.Load()) != i+1 || int(dry.Load()) != i+2 {
			t.Fatal("duplicate dispatch", again)
		}
	}
	mode.Store(1)
	manual.Key = "approved"
	revision := kube.Revision(b.ID, "shop", "web", "uid-web", "17", 3)
	if e := c.PreviewKubeScale(manual, revision); e != nil || puts.Load() != 3 {
		t.Fatal("manual preview dispatched", e)
	}
	if _, e := c.scaleStatus(b.WorkspaceID, receiptID(b.WorkspaceID, manual.Key)); e == nil {
		t.Fatal("preview reserved write key")
	}
	if v, e := c.ScaleKube(manual, revision); e != nil || v.State != "written" {
		t.Fatal("desktop scale failed", v, e)
	}
	n = 4
	if r := accessRPC(c, token, "k8s.scale", p); r.OK || r.Error.Code != "IDEMPOTENCY_CONFLICT" {
		t.Fatal(r)
	}
	if r := accessRPC(c, token, "pending.list", protocol.ListParams{}); !r.OK || len(r.Data.(protocol.Page[protocol.PendingItem]).Items) == 0 {
		t.Fatal("unknown receipt missing", r.Error)
	}
}

func TestKubeStreamOwnership(t *testing.T) {
	var instance atomic.Int32
	received := make(chan string, 8)
	sizes := make(chan string, 8)
	closed := make(chan struct{})
	c, b, token := clusterFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/namespaces/shop/pods/web":
			fmt.Fprintf(w, `{"metadata":{"name":"web","namespace":"shop","uid":"uid-web","resourceVersion":"7"},"status":{"containerStatuses":[{"name":"app","containerID":"runtime://%d","state":{"running":{}}}]}}`, instance.Load())
		case "/api/v1/namespaces/shop/pods/web/log":
			if r.URL.Query().Get("follow") != "true" {
				t.Error("missing follow")
			}
			fmt.Fprint(w, "line "+fixtureBearer[:10])
			w.(http.Flusher).Flush()
			fmt.Fprint(w, fixtureBearer[10:]+"\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(closed)
		case "/api/v1/namespaces/shop/pods/web/exec":
			if r.URL.Query().Get("command") != "/bin/sh" {
				t.Error("non-fixed command")
			}
			ws, e := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"v5.channel.k8s.io"}})
			if e != nil {
				t.Error(e)
				return
			}
			defer ws.CloseNow()
			ctx := context.Background()
			for _, part := range []string{"line " + fixtureBearer[:10] + "\x1b[3", "2m" + fixtureBearer[10:] + "\x1b[0m\r\n\x1b]52;c;hidden\a\x1b[31mred\x1b[0m"} {
				if e = ws.Write(ctx, websocket.MessageBinary, append([]byte{1}, part...)); e != nil {
					return
				}
			}
			for {
				_, buf, e := ws.Read(ctx)
				if e != nil {
					return
				}
				if len(buf) > 0 && buf[0] == 4 {
					sizes <- string(buf[1:])
				}
				if len(buf) > 0 && buf[0] == 0 {
					received <- string(buf[1:])
				}
			}
		default:
			t.Error("wrong endpoint")
			w.WriteHeader(404)
		}
	})
	q := protocol.KubeQuery{ClusterID: b.ID, Namespace: "shop", Pod: "web", Container: "app", Resource: "terminal"}
	if r := accessRPC(c, token, "k8s.read", q); r.OK {
		t.Fatal("read opened exec")
	}
	if r := reviewCluster(t, c, token, "k8s.open", "terminal", q, false); r.OK {
		t.Fatal("refused terminal opened")
	}
	opened := reviewCluster(t, c, token, "k8s.open", "terminal", q, true)
	if !opened.OK {
		t.Fatal(opened.Error)
	}
	id := opened.Data.(protocol.KubeStream).ID
	poll := func(id string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			r := accessRPC(c, token, "k8s.stream", protocol.KubeStreamRequest{ID: id, Action: "read"})
			if !r.OK {
				t.Fatal(r.Error)
			}
			v := r.Data.(protocol.KubeStream)
			if v.Frame != "" {
				t.Fatal("desktop frame returned to AI")
			}
			if strings.Contains(v.Text, "fixture-") || strings.Contains(v.Text, "private-token") {
				t.Fatal("unfiltered output")
			}
			if strings.Contains(v.Text, "line [protected]") {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("filtered output missing")
	}
	poll(id)
	snapshot, e := c.SnapshotDomains(SnapshotDomains{Workspaces: true})
	if e != nil || len(snapshot.KubeBindings) != 1 || snapshot.KubeBindings[0].ID != b.ID {
		t.Fatal("missing project binding", e)
	}
	screen, e := c.KubeStreamAction(protocol.KubeStreamRequest{WorkspaceID: b.WorkspaceID, ID: id, Action: "read"})
	if e != nil || !strings.Contains(screen.Frame, "[protected]") || !strings.Contains(screen.Frame, "red") || strings.Contains(screen.Frame, "fixture-") || strings.Contains(screen.Frame, "hidden") || strings.Contains(screen.Frame, "private-token") {
		t.Fatal("invalid projected desktop screen", e)
	}
	resize := protocol.KubeStreamRequest{WorkspaceID: b.WorkspaceID, ID: id, Action: "resize", Columns: 88, Rows: 23, Sequence: 1}
	if accessRPC(c, token, "k8s.stream", resize).OK {
		t.Fatal("agent resized terminal")
	}
	if _, e = c.KubeStreamAction(resize); e == nil {
		t.Fatal("observer resized terminal")
	}
	p := protocol.KubeStreamRequest{ID: id, Action: "input", Sequence: 1, Input: "test\n"}
	if r := accessRPC(c, token, "k8s.stream", p); r.OK {
		t.Fatal("session granted input")
	}
	control := protocol.KubeStreamRequest{ID: id, Action: "control"}
	if r := reviewCluster(t, c, token, "k8s.stream", "control", control, true); !r.OK {
		t.Fatal(r.Error)
	}
	if r := accessRPC(c, token, "k8s.stream", p); !r.OK {
		t.Fatal(r.Error)
	}
	select {
	case s := <-received:
		if s != p.Input {
			t.Fatal("wrong input")
		}
	case <-time.After(time.Second):
		t.Fatal("no input")
	}
	if r := accessRPC(c, token, "k8s.stream", p); r.OK {
		t.Fatal("replayed input")
	}
	v, e := c.KubeStreamAction(protocol.KubeStreamRequest{WorkspaceID: b.WorkspaceID, ID: id, Action: "takeover"})
	if e != nil {
		t.Fatal(e)
	}
	resize.Sequence = v.Sequence
	if resized, e := c.KubeStreamAction(resize); e != nil || resized.Columns != 88 || resized.Rows != 23 {
		t.Fatal("resize failed", e)
	}
	for _, want := range []string{`{"Width":100,"Height":30}`, `{"Width":88,"Height":23}`} {
		select {
		case got := <-sizes:
			if got != want {
				t.Fatal("remote size", got)
			}
		case <-time.After(time.Second):
			t.Fatal("missing remote resize")
		}
	}
	resize.Columns = 401
	if _, e = c.KubeStreamAction(resize); e == nil {
		t.Fatal("out of range resize")
	}
	p.Sequence = v.Sequence
	if accessRPC(c, token, "k8s.stream", p).OK || accessRPC(c, token, "k8s.stream", protocol.KubeStreamRequest{ID: id, Action: "read"}).OK {
		t.Fatal("AI retained access")
	}
	instance.Add(1)
	p.WorkspaceID = b.WorkspaceID
	if _, e = c.KubeStreamAction(p); e == nil {
		t.Fatal("replaced container accepted input")
	}
	q.Resource = "follow"
	live := accessRPC(c, token, "k8s.open", q)
	if !live.OK {
		t.Fatal(live.Error)
	}
	id = live.Data.(protocol.KubeStream).ID
	poll(id)
	if e = c.RevokeWorkspaceAccess(b.WorkspaceID); e != nil {
		t.Fatal(e)
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("revoke did not stop stream")
	}
	if accessRPC(c, token, "k8s.stream", protocol.KubeStreamRequest{ID: id, Action: "read"}).OK {
		t.Fatal("revoked cursor")
	}
}

func TestKubeScalePreflightAndReadback(t *testing.T) {
	for _, tc := range []struct{ mode, state, readback string }{
		{"invalid", "preflight_failed", ""}, {"changed", "conflict", ""}, {"denied", "denied", ""},
		{"missing", "written", "failed"}, {"replaced", "written", "replaced"},
		{"modified", "written", "desired_changed"}, {"ready", "written", "ready"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			var reads, dry, writes atomic.Int32
			c, b, token := clusterFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "PUT" {
					if r.URL.Query().Get("dryRun") == "All" {
						dry.Add(1)
						if tc.mode == "invalid" {
							w.WriteHeader(422)
							return
						}
					} else {
						if reads.Load() != 2 || dry.Load() != 1 {
							t.Error("missing preflight or recheck")
						}
						writes.Add(1)
						if tc.mode == "denied" {
							w.WriteHeader(403)
							return
						}
					}
					if _, err := io.Copy(w, r.Body); err != nil {
						t.Error(err)
					}
					return
				}
				count := reads.Add(1)
				uid, version, n := "uid-web", "17", 2
				if count == 2 && tc.mode == "changed" {
					version = "18"
				}
				if count == 3 {
					version, n = "19", 3
					switch tc.mode {
					case "missing":
						w.WriteHeader(503)
						return
					case "replaced":
						uid = "uid-other"
					case "modified":
						n = 4
					}
				}
				fmt.Fprintf(w, `{"metadata":{"name":"web","namespace":"shop","uid":"%s","resourceVersion":"%s","generation":4},"spec":{"replicas":%d},"status":{"readyReplicas":3,"replicas":3,"observedGeneration":4}}`, uid, version, n)
			})
			n := 3
			p := protocol.KubeScaleRequest{ClusterID: b.ID, Namespace: "shop", Deployment: "web", Replicas: &n, Key: tc.mode}
			var response protocol.Response
			if tc.mode == "invalid" {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				response = accessRPCContext(ctx, c, token, "k8s.scale", p)
			} else {
				response = reviewCluster(t, c, token, "k8s.scale", "scale", p, true)
			}
			if response.OK != (tc.state == "written") || !response.OK && response.Error.Details["scale_state"] != tc.state {
				t.Fatal(response)
			}
			replay := accessRPC(c, token, "k8s.scale", p)
			if !replay.OK {
				t.Fatal(replay.Error)
			}
			v := replay.Data.(protocol.KubeScale)
			if v.State != tc.state || v.Readback != tc.readback || v.Converged != (tc.mode == "ready") || (v.Ready != nil) != (tc.mode == "ready") {
				t.Fatal(v)
			}
			want := int32(0)
			if tc.state == "written" || tc.state == "denied" {
				want = 1
			}
			if dry.Load() != 1 || writes.Load() != want {
				t.Fatal("unexpected requests", dry.Load(), writes.Load())
			}
		})
	}
}

func TestKubeReplicaListConvergence(t *testing.T) {
	c, b, _ := clusterFixture(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"items":[`)
		for i, s := range []struct{ desired, observed, current, ready, terminating int }{
			{2, 1, 2, 2, 0}, {2, 2, 3, 2, 0}, {0, 2, 1, 0, 0}, {0, 2, 0, 0, 1}, {0, 2, 0, 0, 0}, {2, 2, 2, 2, 0},
		} {
			if i > 0 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"metadata":{"name":"web-%d","namespace":"shop","generation":2},"spec":{"replicas":%d},"status":{"observedGeneration":%d,"replicas":%d,"readyReplicas":%d,"terminatingReplicas":%d}}`, i, s.desired, s.observed, s.current, s.ready, s.terminating)
		}
		fmt.Fprint(w, `]}`)
	})
	for _, kind := range []string{"deployments", "statefulsets"} {
		page, err := c.ReadKube(protocol.KubeQuery{WorkspaceID: b.WorkspaceID, ClusterID: b.ID, Namespace: "shop", Resource: kind})
		if err != nil || len(page.Items) != 6 {
			t.Fatal(page, err)
		}
		for i, want := range []string{"Progressing", "Progressing", "Progressing", "Progressing", "ScaledDown", "Ready"} {
			if page.Items[i].State != want {
				t.Fatal(kind, i, page.Items[i])
			}
		}
	}
}

func TestKubeListMoreThan100(t *testing.T) {
	var expired atomic.Bool
	c, b, _ := clusterFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("limit") != "100" {
			t.Error("unbounded request")
		}
		if expired.Load() {
			w.WriteHeader(410)
			return
		}
		if r.URL.Query().Get("continue") == "after100" {
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"pod-101","namespace":"shop"}}]}`)
			return
		}
		fmt.Fprint(w, `{"metadata":{"continue":"after100"},"items":[`)
		for i := 1; i <= 100; i++ {
			if i > 1 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"metadata":{"name":"pod-%d","namespace":"shop"}}`, i)
		}
		fmt.Fprint(w, `]}`)
	})
	q := protocol.KubeQuery{WorkspaceID: b.WorkspaceID, ClusterID: b.ID, Namespace: "shop", Resource: "pods"}
	first, e := c.ReadKube(q)
	if e != nil || !first.Truncated || len(first.Items) != 100 || first.NextPageToken == "" {
		t.Fatal(first, e)
	}
	q.PageToken = first.NextPageToken
	second, e := c.ReadKube(q)
	if e != nil || second.Truncated || len(second.Items) != 1 || second.Items[0].Name != "pod-101" || second.NextPageToken != "" {
		t.Fatal(second, e)
	}
	expired.Store(true)
	if _, e = c.ReadKube(q); e == nil || asError(e).Code != "KUBE_PAGE_EXPIRED" {
		t.Fatal(e)
	}
}

func TestKubeLogFinalization(t *testing.T) {
	for _, tc := range []struct {
		name, tail, want string
		interrupted      bool
	}{
		{"line", "last line", "last line", false},
		{"prefix", "ending " + fixtureBearer[:7], "ending " + fixtureBearer[:7], false},
		{"secret", "masked " + fixtureBearer, "masked [protected]", false},
		{"project", "ending project-fixture", "ending [protected]", false},
		{"project-prefix", "ending project-fi", "ending project-fi", false},
		{"disconnect", "unconfirmed " + fixtureBearer[:7], "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, b, token := clusterFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/log") {
					if tc.interrupted {
						w.Header().Set("Content-Length", fmt.Sprint(len(tc.tail)+1))
					}
					fmt.Fprint(w, tc.tail)
					return
				}
				fmt.Fprint(w, `{"metadata":{"name":"web","namespace":"shop","uid":"uid-web","resourceVersion":"7"},"status":{"containerStatuses":[{"name":"app","containerID":"runtime://1","state":{"running":{}}}]}}`)
			})
			c.secrets.guard.Store(&secretProtection{projects: map[string]*redact.SecretFilter{
				b.WorkspaceID: redact.NewSecretFilter([]string{"project-fixture"}),
			}})
			opened := accessRPC(c, token, "k8s.open", protocol.KubeQuery{ClusterID: b.ID, Namespace: "shop", Pod: "web", Container: "app", Resource: "follow"})
			if !opened.OK {
				t.Fatal(opened.Error)
			}
			id := opened.Data.(protocol.KubeStream).ID
			deadline := time.Now().Add(3 * time.Second)
			for {
				r := accessRPC(c, token, "k8s.stream", protocol.KubeStreamRequest{ID: id, Action: "read"})
				if !r.OK {
					t.Fatal(r.Error)
				}
				v := r.Data.(protocol.KubeStream)
				if v.State != "running" {
					wantState := "ended"
					if tc.interrupted {
						wantState = "interrupted"
					}
					if v.State != wantState || v.Gap != tc.interrupted || v.Text != tc.want {
						t.Fatalf("unexpected final log %+v", v)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("log did not end")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
