package core

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"time"
	"wingsh/internal/kube"
	"wingsh/internal/protocol"
)

var scaleKey = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func receiptID(workspace, key string) string {
	return fmt.Sprintf("scale_%x", sha256.Sum256([]byte(workspace+"\x00"+key)))
}

func (c *Core) scaleStatus(workspace, id string) (protocol.KubeScale, error) {
	v, err := c.db.ScaleReceipt(workspace, id)
	if err != nil {
		return protocol.KubeScale{}, err
	}
	_, _, err = c.kubeTarget(protocol.KubeQuery{WorkspaceID: workspace, ClusterID: v.ClusterID, Namespace: v.Namespace, Resource: "scale"}, true)
	if err != nil {
		return protocol.KubeScale{}, err
	}
	return v, nil
}

// Manual previews never reserve a write key. Confirmation still validates the
// displayed revision and reruns the preflight; a preview is not a grant.
func (c *Core) PreviewKubeScale(p protocol.KubeScaleRequest, revision string) error {
	if revision == "" {
		return protocol.Fail("CONFIG_CONFLICT", "Refresh the displayed Deployment first")
	}
	_, err := c.runKubeScale(c.ctx, p, "desktop", revision, true)
	return err
}

func (c *Core) ScaleKube(p protocol.KubeScaleRequest, revision string) (protocol.KubeScale, error) {
	if revision == "" {
		return protocol.KubeScale{}, protocol.Fail("CONFIG_CONFLICT", "Refresh and confirm the displayed Deployment first")
	}
	return c.scaleKube(c.ctx, p, "desktop", revision)
}

func (c *Core) scaleKube(ctx context.Context, p protocol.KubeScaleRequest, caller, revision string) (protocol.KubeScale, error) {
	return c.runKubeScale(ctx, p, caller, revision, false)
}

func (c *Core) runKubeScale(ctx context.Context, p protocol.KubeScaleRequest, caller, revision string, preview bool) (v protocol.KubeScale, err error) {
	if !scaleKey.MatchString(p.Key) || p.Replicas == nil || *p.Replicas < 0 || *p.Replicas > 2147483647 || !kube.ValidResourceName(p.Deployment) {
		return v, protocol.Fail("INVALID_ARGUMENT", "Expected deployment, replica count and idempotency key")
	}
	q := protocol.KubeQuery{WorkspaceID: p.WorkspaceID, ClusterID: p.ClusterID, Namespace: p.Namespace, Resource: "scale"}
	b, policy, err := c.kubeTarget(q, true)
	if err != nil {
		return v, err
	}
	ai := revision == ""
	op, err := c.beginKube(ctx, b, q, caller, ai, 88*time.Second)
	if err != nil {
		return v, err
	}
	defer c.endKube(op)
	snap, err := c.kubeConfig(op, b)
	if err != nil {
		return v, err
	}
	v = protocol.KubeScale{ID: receiptID(p.WorkspaceID, p.Key), ClusterID: p.ClusterID, Namespace: p.Namespace, Deployment: p.Deployment, Desired: *p.Replicas, State: "pending"}
	if !preview {
		fresh, err := c.db.ReserveScale(v)
		if err != nil {
			return v, err
		}
		if !fresh {
			old, e := c.scaleStatus(p.WorkspaceID, v.ID)
			if e != nil {
				return v, e
			}
			if old.ClusterID != v.ClusterID || old.Namespace != v.Namespace || old.Deployment != v.Deployment || old.Desired != v.Desired {
				return v, protocol.Fail("IDEMPOTENCY_CONFLICT", "Key already used for another scale request")
			}
			return old, nil
		}
	}
	r := op.review
	r.Deployment, r.Desired = p.Deployment, v.Desired
	defer func() {
		if v.State == "pending" {
			v.State = "stopped"
		}
		if preview {
			err = errors.Join(err, c.kubeAudit(r, "scale_preview_"+v.State))
			return
		}
		persistErr := errors.Join(c.db.SaveScale(v), c.kubeAudit(r, "scale_"+v.State))
		if persistErr != nil {
			err = errors.Join(err, persistErr)
			return
		}
		if err != nil {
			failure := asError(err)
			e := protocol.Fail(failure.Code, failure.Message)
			e.Details["receipt_id"] = v.ID
			e.Details["scale_state"] = v.State
			err = e
		}
	}()
	prev, err := kube.DeploymentState(op.ctx, snap, p.Namespace, p.Deployment)
	if err != nil {
		return v, err
	}
	v.Before = &prev.Desired
	r.Before, r.Identity = prev.Desired, prev.UID+" @ "+prev.Version
	if !ai && revision != kube.Revision(b.ID, p.Namespace, p.Deployment, prev.UID, prev.Version, prev.Desired) {
		v.State = "conflict"
		return v, protocol.Fail("CONFIG_CONFLICT", "Deployment changed; refresh and review again")
	}
	if err = c.checkKube(op); err != nil {
		return v, err
	}
	state, err := kube.Scale(op.ctx, snap, p.Namespace, p.Deployment, prev, v.Desired, true)
	if err != nil {
		v.State = "preflight_failed"
		if state == "conflict" {
			v.State = state
		}
		return v, err
	}
	if err = c.checkKube(op); err != nil {
		return v, err
	}
	if preview {
		v.State = "validated"
		return v, nil
	}
	if err = c.kubeAudit(r, "scale_preflight_passed"); err != nil {
		return v, err
	}
	if err = c.approveKube(op, r, ai && policy == "confirm"); err != nil {
		if asError(err).Code == "PERMISSION_DENIED" {
			v.State = "rejected"
		}
		return v, err
	}
	// Approval may take a minute. Do not advance to uncertain dispatch
	// when the reviewed snapshot has already changed. The PUT still uses
	// the original UID and resourceVersion to cover the final race.
	checked, err := kube.DeploymentState(op.ctx, snap, p.Namespace, p.Deployment)
	if err != nil {
		return v, err
	}
	if checked.UID != prev.UID || checked.Version != prev.Version || checked.Desired != prev.Desired {
		v.State = "conflict"
		return v, protocol.Fail("CONFIG_CONFLICT", "Deployment changed; refresh and review again")
	}
	if err = c.checkKube(op); err != nil {
		return v, err
	}
	// Persist uncertainty before dispatch, including across a Desktop crash.
	v.State = "unknown"
	if err = c.db.SaveScale(v); err != nil {
		return v, err
	}
	v.State, err = kube.Scale(op.ctx, snap, p.Namespace, p.Deployment, prev, v.Desired, false)
	if err != nil {
		if v.State == "unknown" {
			return v, nil
		}
		return v, err
	}
	current, e := kube.DeploymentState(op.ctx, snap, p.Namespace, p.Deployment)
	switch {
	case e != nil:
		v.Readback = "failed"
	case current.UID != prev.UID:
		v.Readback = "replaced"
	case current.Desired != v.Desired:
		v.Readback = "desired_changed"
	default:
		v.Ready = &current.Ready
		v.Converged = current.Converged()
		v.Readback = "progressing"
		if v.Converged {
			v.Readback = "ready"
		}
	}
	return v, nil
}
