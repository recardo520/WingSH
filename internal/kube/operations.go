package kube

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"k8s.io/client-go/rest"
	"net/http"
	"time"
	"wingsh/internal/protocol"
)

func clientFor(s Snapshot) (*http.Client, http.Header, error) {
	cfg, err := rest.TLSConfigFor(&rest.Config{TLSClientConfig: rest.TLSClientConfig{CAData: s.CA, CertData: s.Cert, KeyData: s.Key}})
	if err != nil {
		return nil, nil, protocol.Fail("KUBE_AUTH", "Invalid TLS configuration")
	}
	tr := &http.Transport{TLSClientConfig: cfg, DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 65536, ResponseHeaderTimeout: 10 * time.Second}
	h := http.Header{}
	if s.Token != "" {
		h.Set("Authorization", "Bearer "+s.Token)
	}
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, h, nil
}

func request(ctx context.Context, s Snapshot, method, path string, data []byte) (*http.Response, error) {
	client, h, err := clientFor(s)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, s.Server+path, bytes.NewReader(data))
	if err != nil {
		return nil, protocol.Fail("INVALID_ARGUMENT", "Invalid Kubernetes API server")
	}
	req.Header = h
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, protocol.Fail("KUBE_UNAVAILABLE", "API request failed; check TLS, endpoint or timeout")
	}
	return resp, nil
}

type object struct {
	Metadata struct {
		Name, Namespace, UID, ResourceVersion string
		Generation                            int64
		DeletionTimestamp                     *string
	}
	Spec   struct{ Replicas *int }
	Status struct {
		ReadyReplicas, Replicas, TerminatingReplicas int
		ObservedGeneration                           int64
		ContainerStatuses                            []struct {
			Name, ContainerID string
			State             struct{ Running *struct{} }
		}
	}
}

func fetch(ctx context.Context, s Snapshot, path, namespace, name string) (object, error) {
	var v object
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := request(ctx, s, "GET", path, nil)
	if err != nil {
		return v, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return v, protocol.Fail("KUBE_UNAVAILABLE", "Target unavailable; check access and identity")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	defer clear(data)
	m := &v.Metadata
	if err != nil || len(data) > 4<<20 || json.Unmarshal(data, &v) != nil || m.Namespace != namespace || m.Name != name || m.DeletionTimestamp != nil || !ValidResourceName(m.UID) || len(m.ResourceVersion) > 128 || !validName(m.ResourceVersion) {
		return object{}, protocol.Fail("KUBE_INCOMPLETE", "Target identity unavailable")
	}
	return v, nil
}

// The desktop confirms a specific displayed snapshot, not just a resource name.
func Revision(cluster, namespace, name, uid, version string, desired int) string {
	if uid == "" || version == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%q:%q:%q:%q:%d", cluster, namespace, name, uid, version, desired))))
}

type Deployment struct {
	UID, Version            string
	Desired, Ready, Current int
	Generation, Observed    int64
	Terminating             int
}

// Both list and scale report replica convergence, not rollout completion.
func (d Deployment) Converged() bool {
	return d.Generation > 0 && d.Observed >= d.Generation && d.Desired >= 0 &&
		d.Current == d.Desired && d.Ready == d.Desired && d.Terminating == 0
}

func deploymentPath(namespace, name string) string {
	return "/apis/apps/v1/namespaces/" + namespace + "/deployments/" + name
}
func DeploymentState(ctx context.Context, s Snapshot, ns, name string) (Deployment, error) {
	if !Label(ns) || !ValidResourceName(name) {
		return Deployment{}, protocol.Fail("INVALID_ARGUMENT", "Invalid deployment target")
	}
	v, err := fetch(ctx, s, deploymentPath(ns, name), ns, name)
	if err != nil {
		return Deployment{}, err
	}
	if v.Spec.Replicas == nil || *v.Spec.Replicas < 0 {
		return Deployment{}, protocol.Fail("KUBE_INCOMPLETE", "No replica count")
	}
	return Deployment{
		UID: v.Metadata.UID, Version: v.Metadata.ResourceVersion, Desired: *v.Spec.Replicas,
		Ready: v.Status.ReadyReplicas, Current: v.Status.Replicas, Terminating: v.Status.TerminatingReplicas,
		Generation: v.Metadata.Generation, Observed: v.Status.ObservedGeneration,
	}, nil
}

// Never retry a PUT. Only a verified Scale response is evidence of a write;
// transport errors and malformed responses are not evidence of rejection.
func Scale(ctx context.Context, s Snapshot, ns, name string, prev Deployment, n int, dry bool) (string, error) {
	if !Label(ns) || !ValidResourceName(name) || prev.UID == "" || prev.Version == "" || n < 0 || n > 2147483647 {
		return "failed", protocol.Fail("INVALID_ARGUMENT", "Invalid scale target")
	}
	body, err := json.Marshal(map[string]any{"apiVersion": "autoscaling/v1", "kind": "Scale", "metadata": map[string]string{"name": name, "namespace": ns, "uid": prev.UID, "resourceVersion": prev.Version}, "spec": map[string]int{"replicas": n}})
	if err != nil {
		return "failed", err
	}
	path := deploymentPath(ns, name) + "/scale"
	if dry {
		path += "?dryRun=All"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := request(ctx, s, "PUT", path, body)
	if err != nil {
		return "unknown", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 409, 404:
		return "conflict", protocol.Fail("CONFIG_CONFLICT", "Deployment changed; review a new diff")
	case 400, 401, 403, 422, 429:
		return "denied", protocol.Fail("PERMISSION_DENIED", "Scale was not accepted by the API")
	default:
		return "unknown", protocol.Fail("KUBE_UNAVAILABLE", "Scale response unavailable")
	}
	var v object
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil || len(raw) > 65536 || json.Unmarshal(raw, &v) != nil || v.Metadata.UID != prev.UID || v.Metadata.Name != name || v.Metadata.Namespace != ns || v.Spec.Replicas == nil || *v.Spec.Replicas != n {
		return "unknown", protocol.Fail("KUBE_INCOMPLETE", "Unverified scale response")
	}
	if dry {
		return "validated", nil
	}
	return "written", nil
}
