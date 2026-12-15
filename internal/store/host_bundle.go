package store

import (
	"encoding/json"
	"errors"

	"wingsh/internal/protocol"
)

// ImportHosts creates a whole bundle in one transaction. It never updates an
// existing host, and re-encrypts credentials with this installation's key.
func (s *Store) ImportHosts(hosts []protocol.Host, credentials map[string]HostCredentialMutation, workspaceID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if workspaceID != "" {
		var exists int
		if err = tx.QueryRow("SELECT COUNT(*) FROM workspaces WHERE id=?", workspaceID).Scan(&exists); err != nil {
			return err
		}
		if exists != 1 {
			return errors.New("Target workspace no longer exists")
		}
	}
	for _, host := range hosts {
		body, err := json.Marshal(host)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO hosts(id,body,trusted_key) VALUES(?,?,?)", host.ID, body, host.TrustedKey); err != nil {
			return err
		}
		mutation := credentials[host.ID]
		if err = s.applyCredentialMutationTx(tx, host.ID, &mutation); err != nil {
			return err
		}
		if workspaceID != "" {
			if _, err = tx.Exec("INSERT INTO workspace_hosts(workspace_id,host_id) VALUES(?,?)", workspaceID, host.ID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
