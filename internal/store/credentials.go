package store

import (
	"database/sql"

	"errors"

	"time"
)

var ErrCredentialNotFound = errors.New("本地凭据不存在")

// HostPrivateKeyMutation controls atomic updates to a host's encrypted private
// key inside SaveHostWithCredentials.
type HostPrivateKeyMutation struct {
	Set   []byte
	Clear bool
}

// HostCredentialMutation commits credentials and host metadata together.
type HostCredentialMutation struct {
	ProxyConfig  []byte
	ProxyVersion string
	ClearProxy   bool
	PrivateKey   *HostPrivateKeyMutation
	Secret       *string
	ClearSecret  bool
}

func hostSecretAAD(hostID string) []byte     { return []byte("host-secret:" + hostID) }
func hostPrivateKeyAAD(hostID string) []byte { return []byte("host-private-key:" + hostID) }

func (s *Store) HostSecret(hostID string) (string, error) {
	if s.cipher == nil {
		return "", errors.New("本地凭据加密组件不可用")
	}
	var sealed []byte
	err := s.read.QueryRow("SELECT secret_cipher FROM host_credentials WHERE host_id=?", hostID).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && len(sealed) == 0) {
		return "", ErrCredentialNotFound
	}
	if err != nil {
		return "", err
	}
	plain, err := s.cipher.Open(nil, nil, sealed, hostSecretAAD(hostID))
	if err != nil {
		return "", errors.New("本地凭据解密失败")
	}
	value := string(plain)
	clear(plain)
	return value, nil
}

func (s *Store) HostPrivateKey(hostID string) ([]byte, error) {
	if s.cipher == nil {
		return nil, errors.New("本地凭据加密组件不可用")
	}
	var sealed []byte
	err := s.read.QueryRow("SELECT private_key_cipher FROM host_credentials WHERE host_id=?", hostID).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && len(sealed) == 0) {
		return nil, ErrCredentialNotFound
	}
	if err != nil {
		return nil, err
	}
	plain, err := s.cipher.Open(nil, nil, sealed, hostPrivateKeyAAD(hostID))
	if err != nil {
		return nil, errors.New("本地私钥解密失败")
	}
	return plain, nil
}

func (s *Store) HostPrivateKeyIDs() (map[string]bool, error) {
	rows, err := s.read.Query("SELECT host_id FROM host_credentials WHERE private_key_cipher IS NOT NULL AND length(private_key_cipher) > 0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

func (s *Store) applyCredentialMutationTx(tx *sql.Tx, hostID string, mutation *HostCredentialMutation) error {
	if mutation == nil {
		return nil
	}
	if mutation.ClearProxy {
		if _, err := tx.Exec("DELETE FROM host_proxies WHERE host_id=?", hostID); err != nil {
			return err
		}
	} else if len(mutation.ProxyConfig) > 0 {
		if s.cipher == nil || mutation.ProxyVersion == "" {
			return errors.New("代理配置无法加密")
		}
		sealed := s.cipher.Seal(nil, nil, mutation.ProxyConfig, proxyAAD(hostID, mutation.ProxyVersion))
		if _, err := tx.Exec(`INSERT INTO host_proxies(host_id,version,config_cipher) VALUES(?,?,?)
        ON CONFLICT(host_id) DO UPDATE SET version=excluded.version,config_cipher=excluded.config_cipher`, hostID, mutation.ProxyVersion, sealed); err != nil {
			return err
		}
	}
	if mutation.Secret != nil {
		if s.cipher == nil {
			return errors.New("本地凭据加密组件不可用")
		}
		plain := []byte(*mutation.Secret)
		sealed := s.cipher.Seal(nil, nil, plain, hostSecretAAD(hostID))
		clear(plain)
		if _, err := tx.Exec(`INSERT INTO host_credentials(host_id,secret_cipher,updated_at) VALUES(?,?,?)
 ON CONFLICT(host_id) DO UPDATE SET secret_cipher=excluded.secret_cipher,updated_at=excluded.updated_at`, hostID, sealed, time.Now().UTC().Format(timestampFormat)); err != nil {
			return err
		}
	} else if mutation.ClearSecret {
		if _, err := tx.Exec("UPDATE host_credentials SET secret_cipher=NULL WHERE host_id=?", hostID); err != nil {
			return err
		}
	}
	if err := s.applyPrivateKeyMutationTx(tx, hostID, mutation.PrivateKey); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM host_credentials WHERE host_id=? AND secret_cipher IS NULL AND private_key_cipher IS NULL", hostID)
	return err
}

func (s *Store) applyPrivateKeyMutationTx(tx *sql.Tx, hostID string, mutation *HostPrivateKeyMutation) error {
	if mutation == nil {
		return nil
	}
	now := time.Now().UTC().Format(timestampFormat)
	if len(mutation.Set) > 0 {
		if s.cipher == nil {
			return errors.New("本地凭据加密组件不可用")
		}
		sealed := s.cipher.Seal(nil, nil, mutation.Set, hostPrivateKeyAAD(hostID))
		_, err := tx.Exec(`INSERT INTO host_credentials(host_id,private_key_cipher,updated_at) VALUES(?,?,?)
 ON CONFLICT(host_id) DO UPDATE SET private_key_cipher=excluded.private_key_cipher,updated_at=excluded.updated_at`,
			hostID, sealed, now)
		return err
	}
	if mutation.Clear {
		if _, err := tx.Exec("UPDATE host_credentials SET private_key_cipher=NULL,updated_at=? WHERE host_id=?", now, hostID); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM host_credentials WHERE host_id=? AND secret_cipher IS NULL AND private_key_cipher IS NULL", hostID); err != nil {
			return err
		}
	}
	return nil
}

func proxyAAD(id, version string) []byte { return []byte("host-proxy:" + id + ":" + version) }

func (s *Store) HostProxy(id, version string) ([]byte, error) {
	var sealed []byte
	if s.cipher == nil {
		return nil, errors.New("本地凭据加密组件不可用")
	}
	if err := s.read.QueryRow("SELECT config_cipher FROM host_proxies WHERE host_id=? AND version=?", id, version).Scan(&sealed); err != nil {
		return nil, err
	}
	return s.cipher.Open(nil, nil, sealed, proxyAAD(id, version))
}
