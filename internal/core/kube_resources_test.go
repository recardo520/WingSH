package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"wingsh/internal/protocol"
)

func resourceTestBinding(t *testing.T, c *Core, b protocol.KubeBinding) protocol.KubeBinding {
	t.Helper()
	raw, err := c.db.KubeConfig(b.WorkspaceID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	var record kubeRecord
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	b.ID = protocol.ID("kube")
	b.Resources = []string{"configmaps", "logs", "nodes"}
	b.ReadPolicy, b.MutationPolicy = "auto", "confirm"
	record.Binding = b
	raw, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.db.SaveKubeBinding(b, raw); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestKubeResourceMutationAndIsolation(t *testing.T) {
	var writes, dry, version atomic.Int32
	var conflict, drop atomic.Bool
	version.Store(1)
	object := func() string {
		return fmt.Sprintf(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"namespace":"shop","name":"settings","uid":"uid-config","resourceVersion":"%d"},"data":{"TOKEN":"must-not-leak"}}`, version.Load())
	}
	c, b, token := clusterFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureBearer {
			t.Error("missing cluster authentication")
		}
		if r.URL.Path == "/api/v1" {
			io.WriteString(w, `{"resources":[{"name":"configmaps","kind":"ConfigMap","namespaced":true,"verbs":["list","get","create","update","delete"]},{"name":"nodes","kind":"Node","namespaced":false,"verbs":["get","update"]}]}`)
			return
		}
		if r.URL.Path != "/api/v1/namespaces/shop/configmaps/settings" {
			w.WriteHeader(404)
			return
		}
		if r.Method == "GET" {
			io.WriteString(w, object())
			return
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"resourceVersion":"1"`) || !strings.Contains(string(body), `"uid":"uid-config"`) {
			t.Error("missing server identity guard")
		}
		if r.URL.Query().Get("dryRun") == "All" {
			dry.Add(1)
			io.WriteString(w, object())
			if conflict.Load() {
				version.Add(1)
			}
			return
		}
		writes.Add(1)
		if drop.Load() {
			panic(http.ErrAbortHandler)
		}
		version.Add(1)
		io.WriteString(w, object())
	})
	b = resourceTestBinding(t, c, b)
	q := protocol.KubeQuery{ClusterID: b.ID, Namespace: "shop", Resource: "configmaps", Version: "v1", Name: "settings", Operation: "patch"}
	p := protocol.KubeMutationRequest{Query: q, Key: "patch-1", Object: `{"data":{"setting":"new-value"}}`}
	response := reviewCluster(t, c, token, "k8s.mutate", "patch", p, true)
	if !response.OK {
		t.Fatal(response.Error)
	}
	receipt := response.Data.(protocol.KubeMutation)
	if receipt.State != "written" || receipt.Readback != "matched_version" || writes.Load() != 1 || dry.Load() != 1 {
		t.Fatal(receipt, writes.Load(), dry.Load())
	}
	again := accessRPC(c, token, "k8s.mutate", p)
	if !again.OK || again.Data.(protocol.KubeMutation).ID != receipt.ID || writes.Load() != 1 || dry.Load() != 1 {
		t.Fatal("key replayed write", again.Error)
	}
	p.Object = `{"data":{"different":"value"}}`
	if r := accessRPC(c, token, "k8s.mutate", p); r.OK || r.Error.Code != "IDEMPOTENCY_CONFLICT" {
		t.Fatal("key content changed", r.Error)
	}
	p.Object = `{"data":{"setting":"new-value"}}`
	version.Store(1)
	conflict.Store(true)
	p.Key = "conflict"
	r := reviewCluster(t, c, token, "k8s.mutate", "patch", p, true)
	if r.OK || writes.Load() != 1 || r.Error.Details["mutation_state"] != "conflict" {
		t.Fatal("stale version wrote", r.Error)
	}
	conflict.Store(false)
	version.Store(1)
	p.Key = "reject"
	if r := reviewCluster(t, c, token, "k8s.mutate", "patch", p, false); r.OK || writes.Load() != 1 {
		t.Fatal("rejection wrote", r.Error)
	}
	version.Store(1)
	drop.Store(true)
	p.Key = "unknown"
	if r := reviewCluster(t, c, token, "k8s.mutate", "patch", p, true); r.OK || r.Error.Details["mutation_state"] != "unknown" {
		t.Fatal("lost receipt classified as failure", r.Error)
	}
	if r := accessRPC(c, token, "k8s.mutate", p); !r.OK || r.Data.(protocol.KubeMutation).State != "unknown" || writes.Load() != 2 {
		t.Fatal("unknown replayed", r.Error)
	}
	q.Operation = ""
	read := accessRPC(c, token, "k8s.read", q)
	raw, _ := json.Marshal(read)
	if !read.OK || strings.Contains(string(raw), "must-not-leak") || strings.Contains(string(raw), "new-value") {
		t.Fatal("generic query exposed arbitrary data", read.Error)
	}
	for _, next := range []protocol.KubeQuery{
		{ClusterID: b.ID, Namespace: "other", Resource: "configmaps", Version: "v1", Name: "settings"},
		{ClusterID: b.ID, Namespace: "shop", Resource: "secrets", Version: "v1", Name: "settings"},
		{ClusterID: b.ID, Namespace: "shop", Resource: "nodes", Version: "v1", Name: "node"},
	} {
		if r := accessRPC(c, token, "k8s.read", next); r.OK {
			t.Fatal("scope widened", next)
		}
	}
	// A generic resource named logs cannot acquire the built-in log policy.
	b.MutationPolicy = "deny"
	raw, _ = c.db.KubeConfig(b.WorkspaceID, b.ID)
	var record kubeRecord
	json.Unmarshal(raw, &record)
	b.ID = protocol.ID("kube")
	record.Binding = b
	raw, _ = json.Marshal(record)
	if err := c.db.SaveKubeBinding(b, raw); err != nil {
		t.Fatal(err)
	}
	q.ClusterID, q.Resource, q.Operation = b.ID, "logs", "delete"
	q.WorkspaceID = b.WorkspaceID
	if _, _, err := c.kubeTarget(q, true); err == nil {
		t.Fatal("generic resource used legacy log policy")
	}
}

func TestKubeResourceCreateUpdateDelete(t *testing.T) {
	for _, action := range []string{"create", "update", "delete"} {
		t.Run(action, func(t *testing.T) {
			var present atomic.Bool
			present.Store(action != "create")
			var version, writes atomic.Int32
			version.Store(1)
			object := func() string {
				return fmt.Sprintf(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"namespace":"shop","name":"settings","uid":"resource-uid","resourceVersion":"%d"},"data":{"setting":"value"}}`, version.Load())
			}
			c, binding, token := clusterFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1" {
					io.WriteString(w, `{"resources":[{"name":"configmaps","kind":"ConfigMap","namespaced":true,"verbs":["get","create","update","delete"]}]}`)
					return
				}
				if r.URL.Path != "/api/v1/namespaces/shop/configmaps/settings" && !(action == "create" && r.URL.Path == "/api/v1/namespaces/shop/configmaps") {
					t.Error("unexpected resource route", r.URL.Path)
					w.WriteHeader(404)
					return
				}
				if r.Method == "GET" {
					if !present.Load() {
						w.WriteHeader(404)
						return
					}
					io.WriteString(w, object())
					return
				}
				if r.Method != map[string]string{"create": "POST", "update": "PUT", "delete": "DELETE"}[action] {
					t.Error("unexpected resource method", r.Method)
				}
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("invalid resource payload")
				}
				if action == "delete" {
					preconditions, _ := body["preconditions"].(map[string]any)
					if preconditions["uid"] != "resource-uid" || preconditions["resourceVersion"] != "1" {
						t.Error("deletion lost identity preconditions", preconditions)
					}
				} else {
					metadata, _ := body["metadata"].(map[string]any)
					if action == "update" && (metadata["uid"] != "resource-uid" || metadata["resourceVersion"] != "1") {
						t.Error("update lost identity preconditions", metadata)
					}
					if action == "create" && (metadata["uid"] != nil || metadata["resourceVersion"] != nil) {
						t.Error("create accepted supplied server identity")
					}
				}
				if r.URL.Query().Get("dryRun") != "All" {
					writes.Add(1)
					present.Store(action != "delete")
					version.Add(1)
				}
				if action == "delete" {
					io.WriteString(w, `{"apiVersion":"v1","kind":"Status","status":"Success"}`)
				} else {
					io.WriteString(w, object())
				}
			})
			binding = resourceTestBinding(t, c, binding)
			query := protocol.KubeQuery{ClusterID: binding.ID, Namespace: "shop", Resource: "configmaps", Version: "v1", Name: "settings", Operation: action}
			request := protocol.KubeMutationRequest{Query: query, Key: action}
			if action != "delete" {
				request.Object = `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"namespace":"shop","name":"settings"},"data":{"setting":"value"}}`
			}
			response := reviewCluster(t, c, token, "k8s.mutate", action, request, true)
			if !response.OK {
				t.Fatal(response.Error)
			}
			receipt := response.Data.(protocol.KubeMutation)
			wantReadback := "matched_version"
			if action == "delete" {
				wantReadback = "absent"
			}
			if receipt.State != "written" || receipt.Readback != wantReadback || writes.Load() != 1 {
				t.Fatal("unverified mutation", receipt, writes.Load())
			}
		})
	}
}
