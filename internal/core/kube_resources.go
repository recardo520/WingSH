package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"time"

	"wingsh/internal/kube"
	"wingsh/internal/protocol"
)

func mutationID(workspace, key string) string {
	return fmt.Sprintf("mutation_%x", sha256.Sum256([]byte(workspace+"\x00"+key)))
}

func (c *Core) kubeMutationStatus(workspace, id string) (protocol.KubeMutation, error) {
	v, err := c.db.KubeMutationReceipt(workspace, id)
	if err != nil {
		return v, err
	}
	_, _, err = c.kubeTarget(v.Query, true)
	return v, err
}

func changedResourceFields(before, after []byte, requested string) string {
	var a, b any
	json.Unmarshal(before, &a)
	json.Unmarshal(after, &b)
	var paths []string
	var walk func(string, any, any)
	walk = func(path string, x, y any) {
		if reflect.DeepEqual(x, y) {
			return
		}
		left, lok := x.(map[string]any)
		right, rok := y.(map[string]any)
		if lok || rok {
			keys := map[string]bool{}
			for key := range left {
				keys[key] = true
			}
			for key := range right {
				keys[key] = true
			}
			for key := range keys {
				child := key
				if path != "" {
					child = path + "." + key
				}
				walk(child, left[key], right[key])
			}
			return
		}
		paths = append(paths, path)
	}
	walk("", a, b)
	sort.Strings(paths)
	var object any
	if requested != "" {
		json.Unmarshal([]byte(requested), &object)
	}
	// Show the caller's actual intent without returning unknown fields from
	// an existing CRD. The complete prepared payload remains digest-bound.
	data, _ := json.MarshalIndent(map[string]any{"changed_fields": paths, "requested_object": object, "before_sha256": fmt.Sprintf("%x", sha256.Sum256(before)), "after_sha256": fmt.Sprintf("%x", sha256.Sum256(after))}, "", "  ")
	return string(data)
}

func (c *Core) mutateKube(ctx context.Context, p protocol.KubeMutationRequest, caller string) (v protocol.KubeMutation, err error) {
	q := p.Query
	if !scaleKey.MatchString(p.Key) || len(p.Object) > 1<<20 || q.Version == "" || q.Name == "" || q.PageToken != "" {
		return v, protocol.Fail("INVALID_ARGUMENT", "Expected resource identity, operation, object and a unique key")
	}
	b, policy, err := c.kubeTarget(q, true)
	if err != nil {
		return v, err
	}
	op, err := c.beginKube(ctx, b, q, caller, true, 90*time.Second)
	if err != nil {
		return v, err
	}
	defer c.endKube(op)
	snap, err := c.kubeConfig(op, b)
	if err != nil {
		return v, err
	}
	digest, err := protocol.Digest(p)
	if err != nil {
		return v, err
	}
	v = protocol.KubeMutation{ID: mutationID(q.WorkspaceID, p.Key), Query: q, Digest: digest, State: "pending"}
	fresh, err := c.db.ReserveKubeMutation(v)
	if err != nil {
		return v, err
	}
	if !fresh {
		old, err := c.kubeMutationStatus(q.WorkspaceID, v.ID)
		if err != nil {
			return v, err
		}
		if old.Digest != v.Digest {
			return old, protocol.Fail("IDEMPOTENCY_CONFLICT", "Key already used for different resource content")
		}
		return old, nil
	}
	r := op.review
	r.Action = q.Operation
	defer func() {
		if v.State == "pending" {
			v.State = "stopped"
		}
		err = errors.Join(err, c.db.SaveKubeMutation(v), c.kubeAudit(r, "resource_"+v.State))
		if err != nil {
			failure := asError(err)
			e := protocol.Fail(failure.Code, failure.Message)
			e.Details["receipt_id"], e.Details["mutation_state"] = v.ID, v.State
			err = e
		}
	}()
	change, err := kube.PrepareResource(op.ctx, snap, q, p.Object)
	if err != nil {
		return v, err
	}
	defer clear(change.Before)
	defer clear(change.After)
	v.UID, v.Version = change.UID, change.Version
	r.Identity = q.Name + " / " + change.UID + " @ " + change.Version + " / " + digest
	projected := protocol.KubeResult{Text: changedResourceFields(change.Before, change.After, p.Object)}
	if err = c.filterKube(op.ctx, b, snap, &projected); err != nil {
		return v, err
	}
	r.Diff = projected.Text
	if err = c.checkKube(op); err != nil {
		return v, err
	}
	if _, _, err = kube.WriteResource(op.ctx, snap, change, true); err != nil {
		v.State = "preflight_failed"
		return v, err
	}
	if err = c.approveKube(op, r, policy == "confirm"); err != nil {
		if asError(err).Code == "PERMISSION_DENIED" {
			v.State = "rejected"
		}
		return v, err
	}
	current, err := kube.ResourceState(op.ctx, snap, q, change.Kind)
	if err != nil {
		return v, err
	}
	if q.Operation == "create" && current.State != "Absent" || q.Operation != "create" && (current.UID != change.UID || current.ResourceVersion != change.Version) {
		v.State = "conflict"
		return v, protocol.Fail("CONFIG_CONFLICT", "Resource identity or version changed after review")
	}
	if err = c.checkKube(op); err != nil {
		return v, err
	}
	v.State = "unknown"
	if err = c.db.SaveKubeMutation(v); err != nil {
		return v, err
	}
	var written protocol.KubeResource
	v.State, written, err = kube.WriteResource(op.ctx, snap, change, false)
	if err != nil {
		return v, err
	}
	if written.UID != "" {
		v.UID, v.Version = written.UID, written.ResourceVersion
	}
	if err = c.checkKube(op); err != nil {
		return v, err
	}
	readback, readErr := kube.ResourceState(op.ctx, snap, q, change.Kind)
	switch {
	case readErr != nil:
		v.Readback = "unavailable"
	case q.Operation == "delete" && readback.State == "Absent":
		v.Readback = "absent"
	case q.Operation == "delete" && readback.UID == v.UID && readback.State == "Terminating":
		v.Readback = "terminating"
	case readback.UID != v.UID:
		v.Readback = "replaced"
	case readback.ResourceVersion != v.Version:
		v.Readback = "version_changed"
	default:
		v.Readback = "matched_version"
	}
	return v, nil
}
