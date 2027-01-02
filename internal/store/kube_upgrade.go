package store

import (
	"bytes"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"

	"wingsh/internal/protocol"
)

// Old switches are read only during migration. The encrypted binding must be
// updated in the same transaction as its public metadata and schema version.
func migrateKubePolicies(tx *sql.Tx, aead cipher.AEAD) error {
	rows, err := tx.Query("SELECT workspace_id,id FROM kube_bindings ORDER BY id")
	if err != nil {
		return err
	}
	var bindings [][2]string
	for rows.Next() {
		var entry [2]string
		if err := rows.Scan(&entry[0], &entry[1]); err != nil {
			rows.Close()
			return err
		}
		bindings = append(bindings, entry)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, entry := range bindings {
		if err := migrateKubePolicyBinding(tx, aead, entry[0], entry[1]); err != nil {
			return err
		}
	}
	return nil
}

func migrateKubePolicyBinding(tx *sql.Tx, aead cipher.AEAD, workspace, id string) error {
	var previous, sealed []byte
	if err := tx.QueryRow("SELECT metadata,config_cipher FROM kube_bindings WHERE workspace_id=? AND id=?", workspace, id).Scan(&previous, &sealed); err != nil {
		return err
	}
	metadata, err := migrateKubePolicyMetadata(previous)
	if err != nil {
		return err
	}
	if _, err := decodeBinding(workspace, id, metadata); err != nil {
		return err
	}
	if aead == nil {
		return errors.New("cluster encryption unavailable")
	}
	plain, err := aead.Open(nil, nil, sealed, kubeAAD(workspace, id))
	if err != nil {
		return err
	}
	defer clear(plain)
	var record map[string]json.RawMessage
	if err := json.Unmarshal(plain, &record); err != nil {
		return err
	}
	defer func() {
		for _, value := range record {
			clear(value)
		}
	}()
	if record["Binding"] == nil || record["Config"] == nil {
		return errors.New("invalid encrypted cluster configuration")
	}
	bound, err := migrateKubePolicyMetadata(record["Binding"])
	if err != nil {
		return err
	}
	if !bytes.Equal(bound, metadata) {
		return errors.New("cluster binding mismatch during policy migration")
	}
	if bytes.Equal(previous, metadata) && bytes.Equal(record["Binding"], metadata) {
		return nil
	}
	clear(record["Binding"])
	record["Binding"] = metadata
	updated, err := json.Marshal(record)
	if err != nil {
		return err
	}
	defer clear(updated)
	sealed = aead.Seal(nil, nil, updated, kubeAAD(workspace, id))
	_, err = tx.Exec("UPDATE kube_bindings SET metadata=?,config_cipher=? WHERE workspace_id=? AND id=?", metadata, sealed, workspace, id)
	return err
}

func migrateKubePolicyMetadata(raw []byte) ([]byte, error) {
	var previous struct {
		protocol.KubeBinding
		ScaleEnabled    bool `json:"scale_enabled"`
		TerminalEnabled bool `json:"terminal_enabled"`
	}
	if err := json.Unmarshal(raw, &previous); err != nil {
		return nil, err
	}
	b := previous.KubeBinding
	if b.ScalePolicy == "" {
		b.ScalePolicy = "deny"
		if previous.ScaleEnabled {
			b.ScalePolicy = "confirm"
		}
	}
	if b.TerminalPolicy == "" {
		b.TerminalPolicy = "deny"
		if previous.TerminalEnabled {
			b.TerminalPolicy = "confirm"
		}
	}
	if b.MutationPolicy == "" {
		b.MutationPolicy = "deny"
	}
	if err := validateKubePolicies(b); err != nil {
		return nil, err
	}
	return json.Marshal(b)
}
