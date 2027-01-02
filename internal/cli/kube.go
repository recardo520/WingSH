package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"wingsh/internal/protocol"
)

func (c *cli) kubeCommand(fs *flag.FlagSet, command string) func([]string) error {
	var key, pageToken string
	var group, version string
	var control bool
	if command == "k8s terminal" {
		fs.BoolVar(&control, "control", false, "Request session creation and AI input in the same approval")
	}
	if command == "k8s list" {
		fs.StringVar(&pageToken, "page-token", "", "next_page_token from the same list query")
		fs.StringVar(&group, "group", "", "API group for an explicitly authorized additional resource")
		fs.StringVar(&version, "api-version", "", "API version for a generic metadata query")
	}
	if command == "k8s receipt" {
		fs.StringVar(&key, "key", "", "Original scale idempotency key")
	}
	return func(args []string) error {
		action := strings.TrimPrefix(command, "k8s ")
		q := protocol.KubeQuery{}
		var bindings []protocol.KubeBinding
		var result protocol.KubeResult
		var scale protocol.KubeScale
		var stream protocol.KubeStream
		var inputSequence uint64
		var value, params any
		method := "k8s." + action
		var id string
		switch action {
		case "clusters":
			if len(args) != 0 {
				return invalid("k8s clusters takes no arguments")
			}
			params, value = &q, &bindings
		case "list":
			if len(args) != 3 || version == "" && !(args[2] == "pods" || args[2] == "deployments" || args[2] == "statefulsets" || args[2] == "services") || group != "" && version == "" {
				return invalid("Expected CLUSTER_ID NAMESPACE pods|deployments|statefulsets|services")
			}
			q.ClusterID, q.Namespace, q.Resource = args[0], args[1], args[2]
			q.PageToken = pageToken
			q.Group, q.Version = group, version
			method, params, value = "k8s.read", &q, &result
		case "logs", "follow", "terminal":
			if len(args) != 4 {
				return invalid("Expected CLUSTER_ID NAMESPACE POD CONTAINER")
			}
			q.ClusterID, q.Namespace, q.Resource, q.Pod, q.Container = args[0], args[1], action, args[2], args[3]
			q.Control = control
			if action == "logs" {
				method, params, value = "k8s.read", &q, &result
			} else {
				method, params, value = "k8s.open", &q, &stream
			}
		case "scale":
			if len(args) != 5 {
				return invalid("Expected CLUSTER_ID NAMESPACE DEPLOYMENT REPLICAS KEY")
			}
			n, err := strconv.Atoi(args[3])
			if err != nil || n < 0 || n > 2147483647 || args[4] == "" {
				return invalid("Expected nonnegative replica count and unique key")
			}
			q.ClusterID, q.Namespace = args[0], args[1]
			c.operationKey = args[4]
			params, value = &protocol.KubeScaleRequest{ClusterID: q.ClusterID, Namespace: q.Namespace, Deployment: args[2], Replicas: &n, Key: args[4]}, &scale
		case "receipt":
			if len(args) == 1 && key == "" {
				id = args[0]
			} else if len(args) != 0 || key == "" {
				return invalid("Expected receipt ID or --key KEY")
			}
			params, value = map[string]string{"id": id, "key": key}, &scale
		case "control", "close", "poll", "input":
			if len(args) < 1 || len(args) > 2 || action == "input" && len(args) != 2 || len(args) > 1 && action != "input" && action != "poll" {
				return invalid("Expected STREAM_ID and the cursor or sequence when applicable")
			}
			id = args[0]
			p := &protocol.KubeStreamRequest{ID: id, Action: action}
			if action == "poll" {
				p.Action = "read"
			}
			if len(args) == 2 {
				n, err := strconv.ParseUint(args[1], 10, 64)
				if err != nil {
					return invalid("Expected unsigned cursor or sequence")
				}
				if action == "poll" {
					p.After = n
				} else {
					raw, err := readInput(c.in, 4096)
					if err != nil {
						return err
					}
					if n == 0 || len(raw) == 0 || !utf8.Valid(raw) {
						return invalid("Input and positive sequence required")
					}
					inputSequence = n
					p.Input, p.Sequence = string(raw), n
				}
			}
			method, params, value = "k8s.stream", p, &stream
		default:
			return invalid("Unknown Kubernetes command")
		}
		if err := c.ensureWorkspace(); err != nil {
			return err
		}
		if q.Version != "" {
			if err := c.requireCapability(protocol.KubeResourceCapability); err != nil {
				return err
			}
		}
		if q.Control {
			if err := c.requireCapability(protocol.KubePolicyCapability); err != nil {
				return err
			}
		}
		q.WorkspaceID = c.workspaceID()
		err := c.call(method, params, value, 95*time.Second)
		if method == "k8s.stream" {
			c.stage = "k8s." + action
			if action == "input" {
				c.terminalID = id
			}
		}
		if err != nil {
			return err
		}
		mismatch := protocol.Fail("PROTOCOL_MISMATCH", "Unexpected Kubernetes target; do not replay")
		switch method {
		case "k8s.clusters":
			for _, b := range bindings {
				if b.ID == "" || b.WorkspaceID != q.WorkspaceID {
					return mismatch
				}
			}
		case "k8s.read":
			if result.ClusterID != q.ClusterID || result.Namespace != q.Namespace || result.Resource != q.Resource {
				return mismatch
			}
			if action == "list" && (len(result.Items) > 100 || result.NextPageToken != "" && (!result.Truncated || result.NextPageToken == pageToken)) {
				return mismatch
			}
		case "k8s.scale":
			p := params.(*protocol.KubeScaleRequest)
			if scale.ID == "" || scale.ClusterID != q.ClusterID || scale.Namespace != q.Namespace || scale.Deployment != p.Deployment || scale.Desired != *p.Replicas {
				return mismatch
			}
		case "k8s.receipt":
			if scale.ID == "" || id != "" && scale.ID != id {
				return mismatch
			}
		case "k8s.open":
			if stream.ID == "" || stream.Query != q {
				return mismatch
			}
		case "k8s.stream":
			if stream.ID != id || stream.Query.WorkspaceID != q.WorkspaceID ||
				action == "input" && stream.Sequence != inputSequence+1 {
				return mismatch
			}
		}
		return c.emit(value, func() error {
			b, err := json.MarshalIndent(value, "", "  ")
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(c.out, string(b))
			return err
		})
	}
}
