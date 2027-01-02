package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"wingsh/internal/protocol"
)

func kubeAAD(workspace, id string) []byte { return []byte("kube:" + workspace + ":" + id) }

// Bindings are immutable. Re-import creates a different ID even for the same
// context, so a revoked reference cannot silently acquire a new identity.
func (s *Store) SaveKubeBinding(b protocol.KubeBinding, config []byte) error {
	if err := validateKubePolicies(b); err != nil {
		return err
	}
	if s.cipher == nil || len(config) == 0 {
		return errors.New("cluster encryption unavailable")
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	sealed := s.cipher.Seal(nil, nil, config, kubeAAD(b.WorkspaceID, b.ID))
	return s.changeKube(b.WorkspaceID, b.ID, "import", func(tx *sql.Tx) (sql.Result, error) {
		return tx.Exec("INSERT INTO kube_bindings(id,workspace_id,metadata,config_cipher) VALUES(?,?,?,?)", b.ID, b.WorkspaceID, data, sealed)
	})
}
func (s *Store) DeleteKubeBinding(workspace, id string) error {
	return s.changeKube(workspace, id, "remove", func(tx *sql.Tx) (sql.Result, error) {
		return tx.Exec("DELETE FROM kube_bindings WHERE workspace_id=? AND id=?", workspace, id)
	})
}
func (s *Store) changeKube(workspace, id, action string, change func(*sql.Tx) (sql.Result, error)) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := change(tx)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return protocol.Fail("NOT_FOUND", "Cluster binding not found")
	}
	event, err := json.Marshal(protocol.Activity{Caller: "desktop", Method: "k8s." + action, ResourceID: workspace + "/" + id, RequestID: protocol.ID("audit")})
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO activity(body,created_at) VALUES(?,?)", event, time.Now().UTC().Format(timestampFormat)); err != nil {
		return err
	}
	return tx.Commit()
}
func decodeBinding(workspace, id string, raw []byte) (protocol.KubeBinding, error) {
	var b protocol.KubeBinding
	if err := json.Unmarshal(raw, &b); err != nil {
		return protocol.KubeBinding{}, err
	}
	if b.WorkspaceID != workspace || b.ID != id {
		return protocol.KubeBinding{}, errors.New("invalid cluster binding")
	}
	if err := validateKubePolicies(b); err != nil {
		return protocol.KubeBinding{}, err
	}
	return b, nil
}

func validateKubePolicies(b protocol.KubeBinding) error {
	for _, policy := range []string{b.ReadPolicy, b.LogPolicy, b.ScalePolicy, b.TerminalPolicy, b.MutationPolicy} {
		if policy != "auto" && policy != "confirm" && policy != "deny" {
			return errors.New("invalid cluster policy")
		}
	}
	return nil
}
func (s *Store) KubeBindings(workspace string) ([]protocol.KubeBinding, error) {
	rows, err := s.read.Query("SELECT id,metadata FROM kube_bindings WHERE workspace_id=? ORDER BY id", workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.KubeBinding{}
	for rows.Next() {
		var id string
		var raw []byte
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		b, err := decodeBinding(workspace, id, raw)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
func (s *Store) KubeConfig(workspace, id string) ([]byte, error) {
	var sealed []byte
	if s.cipher == nil {
		return nil, errors.New("cluster encryption unavailable")
	}
	if err := s.read.QueryRow("SELECT config_cipher FROM kube_bindings WHERE workspace_id=? AND id=?", workspace, id).Scan(&sealed); err != nil {
		return nil, err
	}
	return s.cipher.Open(nil, nil, sealed, kubeAAD(workspace, id))
}

// Reserve the operation before approval. The unique ID is derived from the
// workspace and client key, not from the target, so changed intent conflicts.
func (s *Store) ReserveScale(v protocol.KubeScale) (bool, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	res, err := s.db.Exec("INSERT INTO kube_scales(id,binding,state,body) VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING", v.ID, v.ClusterID, v.State, data)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
func (s *Store) SaveScale(v protocol.KubeScale) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	res, err := s.db.Exec("UPDATE kube_scales SET state=?,body=? WHERE id=? AND binding=?", v.State, data, v.ID, v.ClusterID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return protocol.Fail("NOT_FOUND", "Scale receipt unavailable")
	}
	return nil
}
func (s *Store) ScaleReceipt(workspace, id string) (protocol.KubeScale, error) {
	var v protocol.KubeScale
	var raw []byte
	var state, binding string
	err := s.read.QueryRow("SELECT s.body,s.state,s.binding FROM kube_scales s JOIN kube_bindings b ON s.binding=b.id WHERE b.workspace_id=? AND s.id=?", workspace, id).Scan(&raw, &state, &binding)
	if errors.Is(err, sql.ErrNoRows) {
		return v, protocol.Fail("NOT_FOUND", "No scale receipt for this workspace")
	}
	if err != nil {
		return v, err
	}
	if json.Unmarshal(raw, &v) != nil || v.ID != id || v.ClusterID != binding {
		return protocol.KubeScale{}, errors.New("invalid scale receipt")
	}
	v.State = state
	return v, nil
}
func (s *Store) PendingScales(workspace string) ([]protocol.PendingItem, error) {
	rows, err := s.read.Query("SELECT s.id,s.state FROM kube_scales s JOIN kube_bindings b ON s.binding=b.id WHERE b.workspace_id=? AND s.state IN ('pending','unknown')", workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.PendingItem
	for rows.Next() {
		v := protocol.PendingItem{Kind: "kube_scale"}
		if err = rows.Scan(&v.ID, &v.State); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
