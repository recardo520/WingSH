package kube

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
)

func ValidResourceName(s string) bool {
	if len(s) > 253 {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		if !Label(part) {
			return false
		}
	}
	return true
}
func endpoint(q protocol.KubeQuery) (string, error) {
	if q.Version != "" {
		return ResourcePath(q)
	}
	invalid := protocol.Fail("INVALID_ARGUMENT", "Expected an explicit namespace and supported Kubernetes target")
	if !Label(q.Namespace) || len(q.PageToken) > 64 {
		return "", invalid
	}
	prefix := "/api/v1/namespaces/" + q.Namespace + "/"
	if q.Resource == "logs" {
		if q.PageToken != "" || !ValidResourceName(q.Pod) || !Label(q.Container) {
			return "", invalid
		}
		return prefix + "pods/" + q.Pod + "/log?container=" + url.QueryEscape(q.Container) + "&tailLines=200&sinceSeconds=3600&limitBytes=65536", nil
	}
	if q.Pod != "" || q.Container != "" {
		return "", invalid
	}
	switch q.Resource {
	case "pods", "services":
	case "deployments", "statefulsets":
		prefix = "/apis/apps/v1/namespaces/" + q.Namespace + "/"
	default:
		return "", invalid
	}
	return prefix + q.Resource + "?limit=100", nil
}

func Validate(q protocol.KubeQuery) error { _, err := endpoint(q); return err }

// Build an isolated transport. In particular, do not use ambient proxies,
// redirect credentials, or retain TLS sessions after a binding is removed.
func ReadAPI(ctx context.Context, s Snapshot, q protocol.KubeQuery, continuation string) (protocol.KubeResult, string, error) {
	if q.Version != "" {
		return ReadResources(ctx, s, q, continuation)
	}
	result := protocol.KubeResult{ClusterID: q.ClusterID, Namespace: q.Namespace, Resource: q.Resource, Items: []protocol.KubeResource{}}
	path, err := endpoint(q)
	if err != nil {
		return result, "", err
	}
	if (q.PageToken == "") != (continuation == "") {
		return result, "", protocol.Fail("INVALID_ARGUMENT", "Missing or unexpected page cursor")
	}
	if continuation != "" {
		path += "&continue=" + url.QueryEscape(continuation)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := request(ctx, s, "GET", path, nil)
	if err != nil {
		return result, "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 401:
		return result, "", protocol.Fail("KUBE_AUTH", "Update cluster credentials in Desktop")
	case 403:
		return result, "", protocol.Fail("PERMISSION_DENIED", "Kubernetes denied this operation")
	case 410:
		return result, "", protocol.Fail("KUBE_PAGE_EXPIRED", "List snapshot expired; restart from the first page")
	case 429:
		return result, "", protocol.Fail("KUBE_RATE_LIMIT", "API rate limit reached; wait before retrying")
	default:
		return result, "", protocol.Fail("KUBE_UNAVAILABLE", "Kubernetes API did not return success")
	}
	limit := int64(4 << 20)
	if q.Resource == "logs" {
		limit = 65536
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	defer clear(b)
	invalid := protocol.Fail("KUBE_INCOMPLETE", "Incomplete, invalid or oversized API response; output withheld")
	if err != nil || int64(len(b)) > limit || !utf8.Valid(b) {
		return result, "", invalid
	}
	if q.Resource == "logs" {
		result.Text = string(b)
		// The server does not report if older records were omitted. Always mark
		// a bounded time/tail sample as partial rather than proof of completeness.
		result.Truncated = true
		return result, "", nil
	}
	var page struct {
		Metadata struct{ Continue string }
		Items    []struct {
			Metadata struct {
				Name, Namespace, UID, ResourceVersion string
				Generation                            int64
				DeletionTimestamp                     *string
			}
			Spec struct {
				Replicas   *int
				Containers []struct{ Name string }
				Type       string
			}
			Status struct {
				Phase                                        string
				ReadyReplicas, Replicas, TerminatingReplicas int
				ObservedGeneration                           int64
				ContainerStatuses                            []struct{ Ready bool }
			}
		}
	}
	if json.Unmarshal(b, &page) != nil || page.Items == nil || len(page.Items) > 100 || len(page.Metadata.Continue) > 8192 || (continuation != "" && page.Metadata.Continue == continuation) {
		return result, "", invalid
	}
	result.Truncated = page.Metadata.Continue != ""
	for _, v := range page.Items {
		if !ValidResourceName(v.Metadata.Name) || v.Metadata.Namespace != q.Namespace {
			return result, "", invalid
		}
		item := protocol.KubeResource{Name: v.Metadata.Name, State: "Unknown"}
		switch q.Resource {
		case "pods":
			switch v.Status.Phase {
			case "Pending", "Running", "Succeeded", "Failed":
				item.State = v.Status.Phase
			}
			for _, ct := range v.Spec.Containers {
				if !Label(ct.Name) {
					return result, "", invalid
				}
				item.Containers = append(item.Containers, ct.Name)
			}
			item.Desired = len(item.Containers)
			for _, ct := range v.Status.ContainerStatuses {
				if ct.Ready {
					item.Ready++
				}
			}
		case "services":
			switch v.Spec.Type {
			case "ClusterIP", "LoadBalancer", "NodePort", "ExternalName":
				item.State = v.Spec.Type
			}
		default:
			if v.Spec.Replicas == nil || *v.Spec.Replicas < 0 {
				return result, "", invalid
			}
			item.Ready, item.Desired = v.Status.ReadyReplicas, *v.Spec.Replicas
			replicas := Deployment{Generation: v.Metadata.Generation, Observed: v.Status.ObservedGeneration,
				Current: v.Status.Replicas, Ready: item.Ready, Desired: item.Desired, Terminating: v.Status.TerminatingReplicas}
			if q.Resource == "deployments" && v.Metadata.DeletionTimestamp == nil {
				item.Revision = Revision(q.ClusterID, q.Namespace, item.Name, v.Metadata.UID, v.Metadata.ResourceVersion, item.Desired)
			}
			item.State = "Progressing"
			if v.Metadata.DeletionTimestamp != nil {
				item.State = "Terminating"
			} else if replicas.Converged() {
				item.State = "Ready"
				if item.Desired == 0 {
					item.State = "ScaledDown"
				}
			}
		}
		result.Items = append(result.Items, item)
	}
	return result, page.Metadata.Continue, nil
}
