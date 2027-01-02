package core

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"wingsh/internal/protocol"
)

func TestKubeScopedReadAndReview(t *testing.T) {
	c := securityCore(t)
	root := t.TempDir()
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "project", LocalPath: root})
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.SaveWorkspace(WorkspaceInput{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 64)
	if r := accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: root}); !r.OK {
		t.Fatal(r.Error)
	}
	const credential = "fixture-not-a-real-credential"
	var calls atomic.Int32
	inFlight := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer "+credential {
			t.Error("wrong method or authentication")
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/api/v1/namespaces/shop/services":
			close(inFlight)
			<-r.Context().Done()
		case "/api/v1/namespaces/shop/pods":
			if r.URL.Query().Get("continue") != "" {
				if r.URL.Query().Get("continue") != "private+cursor&x=a" || r.URL.Query().Has("x") {
					t.Error("invalid continuation")
				}
				fmt.Fprint(w, `{"items":[{"metadata":{"name":"next","namespace":"shop"}}]}`)
				return
			}
			fmt.Fprint(w, `{"metadata":{"continue":"private+cursor&x=a"},"items":[{"metadata":{"name":"web","namespace":"shop","annotations":{"private":"not-visible"}},"spec":{"containers":[{"name":"app","env":[{"name":"hidden","value":"not-visible"}]}]},"status":{"phase":"Running"}}]}`)
		case "/api/v1/namespaces/shop/pods/web/log":
			if r.URL.Query().Get("container") != "app" || r.URL.Query().Get("limitBytes") == "" {
				t.Error("unbounded log query")
			}
			fmt.Fprint(w, "sample "+credential[:11])
			w.(http.Flusher).Flush()
			fmt.Fprint(w, credential[11:]+"\npassword=example-private-value\n")
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	ca := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	file := filepath.Join(root, "config")
	config := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: unsafe
clusters:
- name: test
  cluster:
    server: %s
    certificate-authority-data: %s
users:
- name: runner
  user:
    token: %s
- name: plugin
  user:
    exec:
      command: not-a-program
      apiVersion: client.authentication.k8s.io/v1
      interactiveMode: Never
contexts:
- name: shop
  context: {cluster: test, user: runner, namespace: shop}
- name: unsafe
  context: {cluster: test, user: plugin}
`, server.URL, ca, credential)
	if err = os.WriteFile(file, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := c.PreviewKube(protocol.KubeSource{Path: file})
	if err != nil || len(p.Contexts) != 2 || p.Contexts[1].Blocked == "" {
		t.Fatal(p, err)
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), credential) {
		t.Fatal("credential in preview")
	}
	b := protocol.KubeBinding{WorkspaceID: w.ID, Context: "shop", ReadPolicy: "auto", LogPolicy: "confirm", ScalePolicy: "deny", TerminalPolicy: "deny", MutationPolicy: "deny", Namespaces: []string{"shop"}}
	incomplete := b
	incomplete.ScalePolicy, incomplete.TerminalPolicy, incomplete.MutationPolicy = "", "", ""
	if _, err = c.ImportKube(protocol.KubeSource{Path: file}, p.Digest, incomplete); err == nil {
		t.Fatal("import accepted missing policies")
	}
	if _, err = c.ImportKube(protocol.KubeSource{Path: file}, "stale", b); err == nil {
		t.Fatal("stale preview accepted")
	}
	b, err = c.ImportKube(protocol.KubeSource{Path: file}, p.Digest, b)
	if err != nil || calls.Load() != 0 {
		t.Fatal("import contacted network or failed", err)
	}
	if err = os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	q := protocol.KubeQuery{ClusterID: b.ID, Namespace: "shop", Resource: "pods"}
	for _, invalid := range []protocol.KubeQuery{
		{ClusterID: b.ID, Namespace: "other", Resource: "pods"},
		{ClusterID: b.ID, Namespace: "shop", Resource: "secrets"},
		{ClusterID: b.ID, Namespace: "shop", Resource: "pods", WorkspaceID: other.ID},
		{ClusterID: b.ID, Namespace: "shop", Resource: "logs", Pod: "../web", Container: "app"},
	} {
		if r := accessRPC(c, token, "k8s.read", invalid); r.OK {
			t.Fatal("invalid read allowed")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("denied read reached server")
	}
	r := accessRPC(c, token, "k8s.read", q)
	if !r.OK {
		t.Fatal(r.Error)
	}
	raw, _ = json.Marshal(r)
	if strings.Contains(string(raw), "not-visible") || !strings.Contains(string(raw), "Running") || !strings.Contains(string(raw), "truncated") {
		t.Fatal(string(raw))
	}
	next := q
	next.PageToken = r.Data.(protocol.KubeResult).NextPageToken
	if next.PageToken == "" || strings.Contains(string(raw), "private+cursor") {
		t.Fatal("missing or leaked cursor")
	}
	wrong := next
	wrong.Resource = "deployments"
	if resp := accessRPC(c, token, "k8s.read", wrong); resp.OK || resp.Error.Code != "KUBE_PAGE_EXPIRED" {
		t.Fatal("cross-resource cursor", resp)
	}
	wrong = next
	wrong.WorkspaceID = w.ID
	if _, e := c.ReadKube(wrong); e == nil {
		t.Fatal("AI cursor accepted on Desktop")
	}
	if calls.Load() != 1 {
		t.Fatal("invalid cursor reached server")
	}
	if resp := accessRPC(c, token, "k8s.read", next); !resp.OK || resp.Data.(protocol.KubeResult).Items[0].Name != "next" {
		t.Fatal(resp)
	}
	q.Resource, q.Pod, q.Container = "logs", "web", "app"
	review := func(allow bool) protocol.Response {
		done := make(chan protocol.Response, 1)
		go func() { done <- accessRPC(c, token, "k8s.read", q) }()
		deadline := time.After(4 * time.Second)
		for {
			changed := c.Changed()
			snapshot, e := c.SnapshotDomains(SnapshotDomains{Workspaces: true})
			if e != nil {
				t.Fatal(e)
			}
			if len(snapshot.PendingKube) > 0 {
				id := snapshot.PendingKube[0].ID
				if e = c.RespondKube(id, allow); e != nil {
					t.Fatal(e)
				}
				if e = c.RespondKube(id, true); e == nil {
					t.Fatal("review reused")
				}
				return <-done
			}
			select {
			case <-changed:
			case result := <-done:
				t.Fatal("missing approval", result.Error)
			case <-deadline:
				t.Fatal("approval timeout")
			}
		}
	}
	if r = review(false); r.OK || calls.Load() != 2 {
		t.Fatal("rejection reached API")
	}
	if r = review(true); !r.OK {
		t.Fatal(r.Error)
	}
	raw, _ = json.Marshal(r)
	if !strings.Contains(string(raw), "sample") || strings.Contains(string(raw), credential) || strings.Contains(string(raw), "example-private-value") {
		t.Fatal("log was not safely projected")
	}
	running := make(chan protocol.Response, 1)
	go func() {
		running <- accessRPC(c, token, "k8s.read", protocol.KubeQuery{ClusterID: b.ID, Namespace: "shop", Resource: "services"})
	}()
	select {
	case <-inFlight:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not reach fixture")
	}
	beforeRemoval := calls.Load()
	if err = c.RemoveKube(w.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case response := <-running:
		if response.OK || response.Data != nil {
			t.Fatal("removed binding released data")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight request not cancelled")
	}
	for _, query := range []protocol.KubeQuery{q, next} {
		if r = accessRPC(c, token, "k8s.read", query); r.OK || calls.Load() != beforeRemoval {
			t.Fatal("removed binding reused")
		}
	}
}
