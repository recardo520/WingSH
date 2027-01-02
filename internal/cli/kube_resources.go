package cli

import (
	"flag"
	"fmt"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

func (c *cli) kubeResourceCommand(fs *flag.FlagSet, command string) func([]string) error {
	var group, version, key, file string
	action := strings.TrimPrefix(command, "k8s ")
	fs.StringVar(&key, "key", "", "Unique write key, or original key for receipt lookup")
	if action != "mutation-receipt" {
		fs.StringVar(&group, "group", "", "Exact Kubernetes API group, empty for the core group")
		fs.StringVar(&version, "api-version", "v1", "Kubernetes API version")
		if action != "delete" && action != "get" {
			fs.StringVar(&file, "file", "", "JSON object or merge patch file, - reads stdin")
		}
	}
	return func(args []string) error {
		q := protocol.KubeQuery{Group: group, Version: version}
		var data []byte
		var err error
		if action != "mutation-receipt" {
			if len(args) != 4 {
				return invalid("Expected CLUSTER_ID NAMESPACE RESOURCE NAME")
			}
			q.ClusterID, q.Namespace, q.Resource, q.Name = args[0], args[1], args[2], args[3]
			if action != "get" && key == "" {
				return invalid("Mutation requires a unique --key")
			}
			if action != "get" && action != "delete" {
				if file == "" {
					return invalid("Mutation requires --file with a JSON object")
				}
				data, err = c.readFile(file, 1<<20)
				if err != nil {
					return err
				}
			}
		}
		if err = c.requireCapability(protocol.KubeResourceCapability); err != nil {
			return err
		}
		if err = c.ensureWorkspace(); err != nil {
			return err
		}
		q.WorkspaceID = c.workspaceID()
		if action == "get" {
			var result protocol.KubeResult
			if err = c.call("k8s.read", q, &result, 95*time.Second); err != nil {
				return err
			}
			if result.ClusterID != q.ClusterID || result.Namespace != q.Namespace || result.Resource != q.Resource || len(result.Items) != 1 || result.Items[0].Name != q.Name {
				return protocol.Fail("PROTOCOL_MISMATCH", "Resource receipt does not match the query")
			}
			return c.emit(result, nil)
		}
		var receipt protocol.KubeMutation
		if action == "mutation-receipt" {
			id := ""
			if len(args) == 1 && key == "" {
				id = args[0]
			} else if len(args) != 0 || key == "" {
				return invalid("Expected receipt ID or --key")
			}
			if err = c.call("k8s.mutation_receipt", map[string]string{"id": id, "key": key}, &receipt, 10*time.Second); err != nil {
				return err
			}
			if receipt.ID == "" || id != "" && receipt.ID != id || receipt.Query.WorkspaceID != q.WorkspaceID {
				return protocol.Fail("PROTOCOL_MISMATCH", "Resource receipt does not match the project")
			}
		} else {
			q.Operation = action
			c.operationKey = key
			if err = c.call("k8s.mutate", protocol.KubeMutationRequest{Query: q, Key: key, Object: string(data)}, &receipt, 95*time.Second); err != nil {
				return err
			}
			if receipt.ID == "" || receipt.Query != q {
				return protocol.Fail("PROTOCOL_MISMATCH", "Resource write receipt does not match the target")
			}
		}
		return c.emit(receipt, func() error {
			_, err := fmt.Fprintf(c.out, "%s %s %s\n", receipt.ID, receipt.State, receipt.Readback)
			return err
		})
	}
}
