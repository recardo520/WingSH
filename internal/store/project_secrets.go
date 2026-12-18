package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
	"wingsh/internal/protocol"
)

// The application key protects the catalog envelope and keyring identifier.
// All saved values and approved bindings inside it require the separate OS key.
func (s *Store) SecretCatalog() (string, []byte, error) {
	var account string
	var b []byte
	err := s.read.QueryRow("SELECT account,sealed FROM project_secrets WHERE id=1").Scan(&account, &b)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	raw, err := s.cipher.Open(nil, nil, b, []byte("project-secrets:v1:"+account))
	return account, raw, err
}

func (s *Store) SaveSecretCatalog(account string, raw []byte, event protocol.Activity) error {
	b, err := json.Marshal(event)
	if err != nil {
		return err
	}
	sealed := s.cipher.Seal(nil, nil, raw, []byte("project-secrets:v1:"+account))
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO project_secrets(id,account,sealed) VALUES(1,?,?) ON CONFLICT(id) DO UPDATE SET account=excluded.account, sealed=excluded.sealed", account, sealed); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO activity(body,created_at) VALUES(?,?)", b, time.Now().UTC().Format(timestampFormat)); err != nil {
		return err
	}
	return tx.Commit()
}
