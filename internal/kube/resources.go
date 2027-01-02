package kube

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

func ResourceKey(q protocol.KubeQuery) string {
	if q.Group == "" {
		return q.Resource
	}
	return q.Resource + "." + q.Group
}

func ResourcePath(q protocol.KubeQuery) (string, error) {
	if !Label(q.Namespace) || !Label(q.Resource) || q.Version == "" || !Label(q.Version) || q.Group != "" && !ValidResourceName(q.Group) || q.Name != "" && !ValidResourceName(q.Name) || len(q.PageToken) > 64 || q.Pod != "" || q.Container != "" || q.Control {
		return "", protocol.Fail("INVALID_ARGUMENT", "Expected an explicit namespaced API resource and version")
	}
	prefix := "/api/" + q.Version
	if q.Group != "" {
		prefix = "/apis/" + q.Group + "/" + q.Version
	}
	path := prefix + "/namespaces/" + q.Namespace + "/" + q.Resource
	if q.Name != "" {
		path += "/" + q.Name
	}
	return path, nil
}

func resourceResponse(ctx context.Context, s Snapshot, method, path string, body []byte) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := request(ctx, s, method, path, body)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil, 404, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		code := "KUBE_UNAVAILABLE"
		switch resp.StatusCode {
		case 400, 422:
			code = "INVALID_ARGUMENT"
		case 401:
			code = "KUBE_AUTH"
		case 403:
			code = "PERMISSION_DENIED"
		case 409:
			code = "CONFIG_CONFLICT"
		case 410:
			code = "KUBE_PAGE_EXPIRED"
		case 429:
			code = "KUBE_RATE_LIMIT"
		}
		return nil, resp.StatusCode, protocol.Fail(code, "Kubernetes resource request was not accepted")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if err != nil || len(data) > 4<<20 {
		clear(data)
		return nil, resp.StatusCode, protocol.Fail("KUBE_INCOMPLETE", "Incomplete resource response")
	}
	return data, resp.StatusCode, nil
}

// Discovery explicitly excludes subresources and cluster-scoped resources.
func Discover(ctx context.Context, s Snapshot, q protocol.KubeQuery, verb string) (string, error) {
	if _, err := ResourcePath(q); err != nil {
		return "", err
	}
	path := "/api/" + q.Version
	if q.Group != "" {
		path = "/apis/" + q.Group + "/" + q.Version
	}
	data, status, err := resourceResponse(ctx, s, "GET", path, nil)
	defer clear(data)
	if err != nil {
		return "", err
	}
	if status == 404 {
		return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "API group or version is unavailable")
	}
	var discovery struct {
		Resources []struct {
			Name, Kind string
			Namespaced bool
			Verbs      []string
		}
	}
	if json.Unmarshal(data, &discovery) != nil {
		return "", protocol.Fail("KUBE_INCOMPLETE", "Invalid API resource discovery")
	}
	for _, resource := range discovery.Resources {
		if resource.Name == q.Resource && resource.Namespaced && slices.Contains(resource.Verbs, verb) && validName(resource.Kind) {
			return resource.Kind, nil
		}
	}
	return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "Namespaced resource or operation is unavailable")
}

func metadataObject(raw []byte, q protocol.KubeQuery, kind string) (map[string]any, protocol.KubeResource, error) {
	var obj map[string]any
	invalid := protocol.Fail("KUBE_INCOMPLETE", "Resource identity does not match the requested target")
	if json.Unmarshal(raw, &obj) != nil {
		return nil, protocol.KubeResource{}, invalid
	}
	m, _ := obj["metadata"].(map[string]any)
	str := func(k string) string { s, _ := m[k].(string); return s }
	v := protocol.KubeResource{Name: str("name"), UID: str("uid"), ResourceVersion: str("resourceVersion"), Kind: kind, State: "Present"}
	if !ValidResourceName(v.Name) || str("namespace") != q.Namespace || q.Name != "" && v.Name != q.Name || v.UID == "" || !validName(v.ResourceVersion) {
		return nil, v, invalid
	}
	if m["deletionTimestamp"] != nil {
		v.State = "Terminating"
	}
	return obj, v, nil
}

func ReadResources(ctx context.Context, s Snapshot, q protocol.KubeQuery, continuation string) (protocol.KubeResult, string, error) {
	result := protocol.KubeResult{ClusterID: q.ClusterID, Namespace: q.Namespace, Resource: q.Resource, Items: []protocol.KubeResource{}}
	verb := "list"
	if q.Name != "" {
		verb = "get"
	}
	kind, err := Discover(ctx, s, q, verb)
	if err != nil {
		return result, "", err
	}
	path, _ := ResourcePath(q)
	if q.Name == "" {
		path += "?limit=100"
		if continuation != "" {
			path += "&continue=" + url.QueryEscape(continuation)
		}
	}
	data, status, err := resourceResponse(ctx, s, "GET", path, nil)
	defer clear(data)
	if err != nil {
		return result, "", err
	}
	if status == 404 {
		return result, "", protocol.Fail("NOT_FOUND", "Resource is absent")
	}
	objects := []json.RawMessage{data}
	next := ""
	if q.Name == "" {
		var list struct {
			Metadata struct{ Continue string }
			Items    []json.RawMessage
		}
		if json.Unmarshal(data, &list) != nil || list.Items == nil || len(list.Items) > 100 || len(list.Metadata.Continue) > 8192 || continuation != "" && list.Metadata.Continue == continuation {
			return result, "", protocol.Fail("KUBE_INCOMPLETE", "Invalid resource page")
		}
		objects, next = list.Items, list.Metadata.Continue
	}
	for _, raw := range objects {
		_, projected, err := metadataObject(raw, q, kind)
		if err != nil {
			return result, "", err
		}
		// No arbitrary spec, annotations, labels, data or status strings cross
		// the boundary. Unknown CRDs can store credentials in any such field.
		result.Items = append(result.Items, projected)
	}
	result.Truncated = next != ""
	return result, next, nil
}

type ResourceChange struct {
	Query         protocol.KubeQuery
	Kind          string
	Before, After []byte
	UID, Version  string
}

func mergeObject(dst, patch map[string]any) map[string]any {
	for key, value := range patch {
		if value == nil {
			delete(dst, key)
			continue
		}
		if child, ok := value.(map[string]any); ok {
			prev, _ := dst[key].(map[string]any)
			if prev == nil {
				prev = map[string]any{}
			}
			dst[key] = mergeObject(prev, child)
		} else {
			dst[key] = value
		}
	}
	return dst
}

func PrepareResource(ctx context.Context, s Snapshot, q protocol.KubeQuery, body string) (ResourceChange, error) {
	change := ResourceChange{Query: q}
	verb := q.Operation
	if verb == "patch" {
		verb = "update"
	}
	if !slices.Contains([]string{"create", "update", "delete"}, verb) || !ValidResourceName(q.Name) || q.PageToken != "" {
		return change, protocol.Fail("INVALID_ARGUMENT", "Expected create, update, merge patch or delete with a resource name")
	}
	kind, err := Discover(ctx, s, q, verb)
	if err != nil {
		return change, err
	}
	change.Kind = kind
	path, _ := ResourcePath(q)
	before, status, err := resourceResponse(ctx, s, "GET", path, nil)
	if err != nil {
		return change, err
	}
	defer clear(before)
	if q.Operation == "create" && status != 404 || q.Operation != "create" && status == 404 {
		return change, protocol.Fail("CONFIG_CONFLICT", "Resource existence changed")
	}
	var current map[string]any
	if status != 404 {
		var identity protocol.KubeResource
		current, identity, err = metadataObject(before, q, kind)
		if err != nil {
			return change, err
		}
		if identity.State == "Terminating" {
			return change, protocol.Fail("CONFIG_CONFLICT", "Resource is terminating")
		}
		change.UID, change.Version = identity.UID, identity.ResourceVersion
		change.Before = append([]byte(nil), before...)
	}
	if q.Operation == "delete" {
		if strings.TrimSpace(body) != "" {
			return change, protocol.Fail("INVALID_ARGUMENT", "Delete accepts no object body")
		}
		change.After, err = json.Marshal(map[string]any{"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": map[string]string{"uid": change.UID, "resourceVersion": change.Version}})
		return change, err
	}
	var desired map[string]any
	if len(body) > 1<<20 || protocol.DecodeSecretJSON([]byte(body), &desired) != nil || desired == nil {
		return change, protocol.Fail("INVALID_ARGUMENT", "Expected a JSON object up to 1 MiB without duplicate keys")
	}
	if q.Operation == "patch" {
		desired = mergeObject(current, desired)
	}
	api := q.Version
	if q.Group != "" {
		api = q.Group + "/" + q.Version
	}
	m, _ := desired["metadata"].(map[string]any)
	if desired["apiVersion"] != api || desired["kind"] != kind || m == nil || m["namespace"] != q.Namespace || m["name"] != q.Name || m["generateName"] != nil || desired["status"] != nil && q.Operation != "patch" {
		return change, protocol.Fail("INVALID_ARGUMENT", "Object identity must match the approved API target")
	}
	if q.Operation == "create" {
		if m["uid"] != nil || m["resourceVersion"] != nil {
			return change, protocol.Fail("INVALID_ARGUMENT", "Create must omit server identity")
		}
	} else {
		if uid, ok := m["uid"]; ok && uid != change.UID {
			return change, protocol.Fail("CONFIG_CONFLICT", "Object UID changed")
		}
		if version, ok := m["resourceVersion"]; ok && version != change.Version {
			return change, protocol.Fail("CONFIG_CONFLICT", "Object version changed")
		}
		m["uid"], m["resourceVersion"] = change.UID, change.Version
		delete(desired, "status")
		delete(m, "managedFields")
	}
	change.After, err = json.Marshal(desired)
	return change, err
}

func WriteResource(ctx context.Context, s Snapshot, change ResourceChange, dry bool) (string, protocol.KubeResource, error) {
	q := change.Query
	path, err := ResourcePath(q)
	if err != nil {
		return "failed", protocol.KubeResource{}, err
	}
	method := "PUT"
	if q.Operation == "create" {
		method = "POST"
		path = strings.TrimSuffix(path, "/"+q.Name)
	}
	if q.Operation == "delete" {
		method = "DELETE"
	}
	if dry {
		path += "?dryRun=All"
	}
	data, status, err := resourceResponse(ctx, s, method, path, change.After)
	defer clear(data)
	if err != nil {
		state := "unknown"
		if status >= 400 && status < 500 {
			state = "rejected"
		}
		if status == 409 {
			state = "conflict"
		}
		return state, protocol.KubeResource{}, err
	}
	if status == 404 {
		return "conflict", protocol.KubeResource{}, protocol.Fail("CONFIG_CONFLICT", "Resource disappeared")
	}
	if q.Operation == "delete" {
		var object map[string]any
		if json.Unmarshal(data, &object) != nil {
			return "unknown", protocol.KubeResource{}, protocol.Fail("KUBE_INCOMPLETE", "Unverified deletion response")
		}
		if object["kind"] == "Status" && object["status"] == "Success" {
			if dry {
				return "validated", protocol.KubeResource{}, nil
			}
			return "written", protocol.KubeResource{}, nil
		}
	}
	_, identity, err := metadataObject(data, q, change.Kind)
	if err != nil || change.UID != "" && identity.UID != change.UID {
		return "unknown", identity, protocol.Fail("KUBE_INCOMPLETE", "Unverified resource write response")
	}
	if dry {
		return "validated", identity, nil
	}
	return "written", identity, nil
}

func ResourceState(ctx context.Context, s Snapshot, q protocol.KubeQuery, kind string) (protocol.KubeResource, error) {
	path, err := ResourcePath(q)
	if err != nil {
		return protocol.KubeResource{}, err
	}
	data, status, err := resourceResponse(ctx, s, "GET", path, nil)
	defer clear(data)
	if err != nil {
		return protocol.KubeResource{}, err
	}
	if status == 404 {
		return protocol.KubeResource{State: "Absent"}, nil
	}
	_, identity, err := metadataObject(data, q, kind)
	return identity, err
}
