package store

import (
	"crypto/cipher"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
)

// ValidateEncryptionKey opens the control database in read-only mode and samples
// existing ciphertext to validate a master key before opening it.
func ValidateEncryptionKey(dir string, aead cipher.AEAD) error {
	if aead == nil {
		return errors.New("数据库加密组件不可用")
	}
	abs, err := filepath.Abs(filepath.Join(dir, "wingsh.db"))
	if err != nil {
		return err
	}
	uriPath := filepath.ToSlash(abs)
	if filepath.VolumeName(abs) != "" && uriPath[0] != '/' {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, sample := range []struct{ table, column, query string }{
		{"app_privacy", "terms_cipher", `SELECT terms_cipher,'privacy:app' FROM app_privacy WHERE length(terms_cipher)>0 LIMIT 1`},
		{"app_privacy", "allow_cipher", `SELECT allow_cipher,'privacy:allow' FROM app_privacy WHERE length(allow_cipher)>0 LIMIT 1`},
		{"jobs", "script_cipher", `SELECT script_cipher,id||':'||json_extract(CAST(body AS TEXT),'$.execution_digest') FROM jobs WHERE length(script_cipher)>0 LIMIT 1`},
		{"file_changes", "body_cipher", `SELECT body_cipher,'file-change:'||id FROM file_changes WHERE length(body_cipher)>0 LIMIT 1`},
		{"kube_bindings", "config_cipher", `SELECT config_cipher,'kube:'||workspace_id||':'||id FROM kube_bindings LIMIT 1`},
		{"host_proxies", "config_cipher", `SELECT config_cipher,'host-proxy:'||host_id||':'||version FROM host_proxies LIMIT 1`},
		{"host_credentials", "secret_cipher", `SELECT secret_cipher,'host-secret:'||host_id FROM host_credentials WHERE length(secret_cipher)>0 LIMIT 1`},
		{"host_credentials", "private_key_cipher", `SELECT private_key_cipher,'host-private-key:'||host_id FROM host_credentials WHERE length(private_key_cipher)>0 LIMIT 1`},
	} {
		var present int
		if err = db.QueryRow("SELECT COUNT(*) FROM pragma_table_info(?) WHERE name=?", sample.table, sample.column).Scan(&present); err != nil {
			return err
		}
		if present == 0 {
			continue
		}
		var sealed []byte
		var aad string
		err = db.QueryRow(sample.query).Scan(&sealed, &aad)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		plain, err := aead.Open(nil, nil, sealed, []byte(aad))
		clear(plain)
		if err != nil {
			return fmt.Errorf("原密钥无法解密 %s 中的数据", sample.table)
		}
	}
	return nil
}
