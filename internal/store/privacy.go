package store

import (
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"

	"wingsh/internal/privacyconfig"
	"wingsh/internal/protocol"
)

// AppPrivacy owns scope selection; the text engine only receives Config.
type AppPrivacy struct {
	privacyconfig.Config
	Scope   string   `json:"scope"`
	HostIDs []string `json:"host_ids"`
}

func DefaultPrivacy() AppPrivacy {
	c := privacyconfig.DefaultConfig()
	c.Network, c.PII = false, false
	return AppPrivacy{Config: c, Scope: "all", HostIDs: []string{}}
}
func NormalizePrivacy(c AppPrivacy) (AppPrivacy, error) {
	var err error
	c.Config, err = privacyconfig.Normalize(c.Config)
	if err != nil {
		return c, err
	}
	if c.Scope == "" {
		c.Scope = "all"
	}
	if c.Scope != "all" && c.Scope != "production" && c.Scope != "selected" {
		return c, protocol.Fail("INVALID_ARGUMENT", "隐私生效范围必须为 all、production 或 selected")
	}
	ids := []string{}
	if c.Scope == "selected" {
		seen := map[string]bool{}
		for _, id := range c.HostIDs {
			if id == "" {
				return c, protocol.Fail("INVALID_ARGUMENT", "指定主机 ID 不能为空")
			}
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
	}
	c.HostIDs = ids
	return c, nil
}

const appPrivacySchema = `CREATE TABLE app_privacy(
 id INTEGER PRIMARY KEY CHECK(id=1),
 mode TEXT NOT NULL CHECK(mode IN ('off','rules','rules+model')),
 scope TEXT NOT NULL CHECK(scope IN ('all','production','selected')),
 host_ids BLOB NOT NULL,
 redact_secrets INTEGER NOT NULL, redact_network INTEGER NOT NULL, hide_host_meta INTEGER NOT NULL,
 redact_pii INTEGER NOT NULL DEFAULT 1, model_score REAL NOT NULL DEFAULT 0.8, allow_cipher BLOB,
 terms_cipher BLOB, revision INTEGER NOT NULL CHECK(revision>=1),
 alias_ttl_hours INTEGER NOT NULL DEFAULT 12);`
const privacyColumns = "mode,scope,host_ids,redact_secrets,redact_network,hide_host_meta,terms_cipher,revision,redact_pii,model_score,allow_cipher,alias_ttl_hours"

var appPrivacyAAD = []byte("privacy:app")

type privacyRow interface{ Scan(...any) error }

func decodePrivacy(row privacyRow, aead cipher.AEAD) (AppPrivacy, error) {
	c := DefaultPrivacy()
	var ids, sealed, allowSealed []byte
	if err := row.Scan(&c.Mode, &c.Scope, &ids, &c.Secrets, &c.Network, &c.HideHostMeta, &sealed, &c.Revision, &c.PII, &c.ModelScore, &allowSealed, &c.AliasTTLHours); err != nil {
		return c, err
	}
	if err := json.Unmarshal(ids, &c.HostIDs); err != nil {
		return c, protocol.Fail("PRIVACY_CONFIG_INVALID", "隐私主机范围损坏")
	}
	if len(sealed) > 0 {
		if aead == nil {
			return c, protocol.Fail("PRIVACY_CONFIG_INVALID", "隐私词表加密组件不可用")
		}
		plain, err := aead.Open(nil, nil, sealed, appPrivacyAAD)
		if err != nil {
			return c, protocol.Fail("PRIVACY_CONFIG_INVALID", "隐私词表解密失败")
		}
		if err = json.Unmarshal(plain, &c.CustomTerms); err != nil {
			return c, protocol.Fail("PRIVACY_CONFIG_INVALID", "隐私词表损坏")
		}
	}
	if len(allowSealed) > 0 {
		if aead == nil {
			return c, protocol.Fail("PRIVACY_CONFIG_INVALID", "隐私例外加密组件不可用")
		}
		plain, err := aead.Open(nil, nil, allowSealed, []byte("privacy:allow"))
		if err != nil {
			return c, protocol.Fail("PRIVACY_CONFIG_INVALID", "隐私例外解密失败")
		}
		if err := json.Unmarshal(plain, &c.AllowTerms); err != nil {
			return c, protocol.Fail("PRIVACY_CONFIG_INVALID", "隐私例外损坏")
		}
	}
	return NormalizePrivacy(c)
}
func (s *Store) AppPrivacy() (AppPrivacy, error) {
	return decodePrivacy(s.read.QueryRow("SELECT "+privacyColumns+" FROM app_privacy WHERE id=1"), s.cipher)
}

// Caller owns the transaction. Revision and existence validation share its snapshot.
func writePrivacy(tx *sql.Tx, aead cipher.AEAD, c AppPrivacy) (AppPrivacy, error) {
	var err error
	c, err = NormalizePrivacy(c)
	if err != nil {
		return c, err
	}
	idsToCheck := append([]string{}, c.HostIDs...)
	for _, term := range c.AllowTerms {
		if term.HostID != "" {
			idsToCheck = append(idsToCheck, term.HostID)
		}
	}
	for _, id := range idsToCheck {
		var exists int
		err = tx.QueryRow("SELECT 1 FROM hosts WHERE id=?", id).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return c, protocol.Fail("NOT_FOUND", "指定的隐私保护主机不存在: "+id)
		}
		if err != nil {
			return c, err
		}
	}
	if aead == nil {
		return c, protocol.Fail("PRIVACY_CONFIG_INVALID", "隐私词表加密组件不可用")
	}
	terms, err := json.Marshal(c.CustomTerms)
	if err != nil {
		return c, err
	}
	sealed := aead.Seal(nil, nil, terms, appPrivacyAAD)
	allowPlain, err := json.Marshal(c.AllowTerms)
	if err != nil {
		return c, err
	}
	allowSealed := aead.Seal(nil, nil, allowPlain, []byte("privacy:allow"))
	ids, err := json.Marshal(c.HostIDs)
	if err != nil {
		return c, err
	}
	err = tx.QueryRow(`INSERT INTO app_privacy(id,`+privacyColumns+`) VALUES(1,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET mode=excluded.mode,scope=excluded.scope,host_ids=excluded.host_ids,
 redact_secrets=excluded.redact_secrets,redact_network=excluded.redact_network,hide_host_meta=excluded.hide_host_meta,
 terms_cipher=excluded.terms_cipher,redact_pii=excluded.redact_pii,model_score=excluded.model_score,allow_cipher=excluded.allow_cipher,alias_ttl_hours=excluded.alias_ttl_hours,revision=app_privacy.revision+1 RETURNING revision`,
		c.Mode, c.Scope, ids, c.Secrets, c.Network, c.HideHostMeta, sealed, max(1, c.Revision), c.PII, c.ModelScore, allowSealed, c.AliasTTLHours).Scan(&c.Revision)
	return c, err
}
func (s *Store) SaveAppPrivacy(c AppPrivacy) (AppPrivacy, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	c, err = writePrivacy(tx, s.cipher, c)
	if err != nil {
		return c, err
	}
	if _, err = tx.Exec(`INSERT INTO activity(body,created_at) VALUES('{"method":"privacy.updated"}',strftime('%Y-%m-%dT%H:%M:%fZ','now'))`); err != nil {
		return c, err
	}
	return c, tx.Commit()
}
