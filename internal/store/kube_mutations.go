package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"wingsh/internal/protocol"
)

func (s *Store) ReserveKubeMutation(v protocol.KubeMutation) (bool, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	res, err := s.db.Exec("INSERT INTO kube_mutations(id,binding,state,body) VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING", v.ID, v.Query.ClusterID, v.State, data)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) SaveKubeMutation(v protocol.KubeMutation) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	res, err := s.db.Exec("UPDATE kube_mutations SET state=?,body=? WHERE id=? AND binding=?", v.State, data, v.ID, v.Query.ClusterID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return protocol.Fail("NOT_FOUND", "Resource receipt unavailable")
	}
	return err
}

func (s *Store) KubeMutationReceipt(workspace, id string) (protocol.KubeMutation, error) {
	var v protocol.KubeMutation
	var data []byte
	var state, binding string
	err := s.read.QueryRow("SELECT m.body,m.state,m.binding FROM kube_mutations m JOIN kube_bindings b ON m.binding=b.id WHERE b.workspace_id=? AND m.id=?", workspace, id).Scan(&data, &state, &binding)
	if errors.Is(err, sql.ErrNoRows) {
		return v, protocol.Fail("NOT_FOUND", "Resource receipt unavailable in this workspace")
	}
	if err != nil {
		return v, err
	}
	if json.Unmarshal(data, &v) != nil || v.ID != id || v.Query.WorkspaceID != workspace || v.Query.ClusterID != binding {
		return protocol.KubeMutation{}, errors.New("invalid resource receipt")
	}
	v.State = state
	return v, nil
}

func (s *Store) PendingKubeMutations(workspace string) ([]protocol.PendingItem, error) {
	rows, err := s.read.Query("SELECT m.id,m.state FROM kube_mutations m JOIN kube_bindings b ON m.binding=b.id WHERE b.workspace_id=? AND m.state IN ('pending','unknown')", workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []protocol.PendingItem
	for rows.Next() {
		v := protocol.PendingItem{Kind: "kube_mutation"}
		if err := rows.Scan(&v.ID, &v.State); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
