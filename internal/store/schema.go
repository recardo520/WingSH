package store

import (
	"crypto/cipher"
	"database/sql"
	"fmt"
)

const schemaVersion = 9

const kubeMutationSchema = `CREATE TABLE IF NOT EXISTS kube_mutations(
 id TEXT PRIMARY KEY, binding TEXT NOT NULL REFERENCES kube_bindings(id) ON DELETE CASCADE,
 state TEXT NOT NULL, body BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS kube_mutations_pending ON kube_mutations(state,binding);`

const fileResultSchema = `CREATE TABLE IF NOT EXISTS file_change_results(
 change_id TEXT PRIMARY KEY REFERENCES file_changes(id) ON DELETE CASCADE,
 result_cipher BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS file_uploads_staged_expiry ON file_uploads(expires_at) WHERE total_size>=0;
 CREATE INDEX IF NOT EXISTS file_uploads_orphan_expiry ON file_uploads(expires_at) WHERE total_size=-2;`

const kubeScaleSchema = `CREATE TABLE IF NOT EXISTS kube_scales(
 id TEXT PRIMARY KEY, binding TEXT NOT NULL REFERENCES kube_bindings(id) ON DELETE CASCADE,
 state TEXT NOT NULL, body BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS kube_scales_pending ON kube_scales(state,binding);`

const kubeSchema = `CREATE TABLE IF NOT EXISTS kube_bindings(
 id TEXT PRIMARY KEY,
 workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 metadata BLOB NOT NULL,
 config_cipher BLOB NOT NULL);
 CREATE INDEX IF NOT EXISTS kube_workspace ON kube_bindings(workspace_id);`

const proxySchema = `CREATE TABLE IF NOT EXISTS host_proxies(
 host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
 version TEXT NOT NULL,
 config_cipher BLOB NOT NULL);`

const secretSchema = `CREATE TABLE IF NOT EXISTS project_secrets(
 id INTEGER PRIMARY KEY CHECK(id=1), account TEXT NOT NULL, sealed BLOB NOT NULL);`

const controlSchema = `CREATE TABLE app_schema(version INTEGER NOT NULL);
INSERT INTO app_schema VALUES(9);
CREATE TABLE hosts(id TEXT PRIMARY KEY, body BLOB NOT NULL, trusted_key TEXT NOT NULL DEFAULT '');
CREATE TABLE jobs(id TEXT PRIMARY KEY, host_id TEXT NOT NULL, idem_key TEXT NOT NULL UNIQUE, submission_digest TEXT NOT NULL, state TEXT NOT NULL, created_at TEXT NOT NULL, body BLOB NOT NULL, script_cipher BLOB, audit_expires_at TEXT, archived INTEGER NOT NULL DEFAULT 0);
CREATE INDEX jobs_order ON jobs(created_at DESC,id DESC);
CREATE INDEX jobs_host ON jobs(host_id,state);
CREATE TABLE audit(id INTEGER PRIMARY KEY, job_id TEXT NOT NULL, event TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE activity(id INTEGER PRIMARY KEY, body BLOB NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE workspaces(id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, local_path TEXT NOT NULL DEFAULT '', body BLOB NOT NULL);
CREATE UNIQUE INDEX workspace_local_path ON workspaces(local_path) WHERE local_path != '';
CREATE TABLE workspace_hosts(
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
		PRIMARY KEY(workspace_id,host_id));
CREATE INDEX workspace_hosts_host ON workspace_hosts(host_id);
CREATE TABLE output_cleanup(owner_id TEXT PRIMARY KEY);
CREATE TABLE deleted_hosts(id TEXT PRIMARY KEY, body BLOB NOT NULL);
CREATE TABLE job_tombstones(job_id TEXT PRIMARY KEY, host_id TEXT NOT NULL, idem_key TEXT NOT NULL UNIQUE, submission_digest TEXT NOT NULL, deleted_at TEXT NOT NULL);
CREATE TABLE terminal_sessions(
 id TEXT PRIMARY KEY,host_id TEXT NOT NULL,created_at TEXT NOT NULL,ended_at TEXT,access_revoked INTEGER NOT NULL DEFAULT 0,body BLOB NOT NULL);
CREATE INDEX terminal_sessions_host ON terminal_sessions(host_id);
CREATE INDEX terminal_sessions_unfinished ON terminal_sessions(ended_at);
CREATE INDEX terminal_sessions_order ON terminal_sessions(created_at DESC,id DESC);
CREATE TABLE ssh_imports(host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,source_path TEXT NOT NULL,alias TEXT NOT NULL,body BLOB NOT NULL,UNIQUE(source_path,alias));
CREATE TABLE file_changes(id TEXT PRIMARY KEY,host_id TEXT NOT NULL,idem_key TEXT UNIQUE NOT NULL,body_cipher BLOB NOT NULL, summary_cipher BLOB NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE file_uploads(id TEXT PRIMARY KEY,idem_key TEXT UNIQUE NOT NULL,host_id TEXT NOT NULL,total_size INTEGER NOT NULL,expires_at TEXT NOT NULL,body BLOB NOT NULL);
CREATE TABLE privacy_stats_daily (
 day TEXT NOT NULL, host_id TEXT NOT NULL, channel TEXT NOT NULL, category TEXT NOT NULL, engine TEXT NOT NULL,
 hits INTEGER NOT NULL DEFAULT 0, restored INTEGER NOT NULL DEFAULT 0, blocked INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(day,host_id,channel,category,engine));
CREATE INDEX privacy_stats_daily_day ON privacy_stats_daily(day);
CREATE TABLE privacy_guard_events(id INTEGER PRIMARY KEY AUTOINCREMENT,created_at TEXT NOT NULL,host_id TEXT NOT NULL,reason TEXT NOT NULL,channel TEXT NOT NULL);
CREATE INDEX privacy_guard_events_created ON privacy_guard_events(created_at DESC);
CREATE TABLE host_credentials(
 host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
 secret_cipher BLOB,
 private_key_cipher BLOB,
 updated_at TEXT NOT NULL);
CREATE TABLE workspace_sessions(
 token_hash TEXT PRIMARY KEY,
 session_id TEXT NOT NULL,
 caller TEXT NOT NULL,
 workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
 generation INTEGER NOT NULL DEFAULT 1,
 revoked INTEGER NOT NULL DEFAULT 0);
CREATE INDEX workspace_sessions_workspace ON workspace_sessions(workspace_id);
CREATE INDEX file_changes_order ON file_changes(created_at DESC,id DESC);
CREATE INDEX file_changes_host ON file_changes(host_id,created_at DESC,id DESC);`

// Recognized upgrades are transactional. An unsupported layout is left intact.
func initializeSchema(db *sql.DB, aead cipher.AEAD) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var tables int
	if err = tx.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&tables); err != nil {
		return err
	}
	if tables == 0 {
		if _, err = tx.Exec(controlSchema + appPrivacySchema + secretSchema + proxySchema + kubeSchema + kubeScaleSchema + fileResultSchema + kubeMutationSchema); err != nil {
			return err
		}
		if _, err = writePrivacy(tx, aead, DefaultPrivacy()); err != nil {
			return err
		}
	} else {
		var version, count int
		if err = tx.QueryRow("SELECT COUNT(*), MIN(version) FROM app_schema").Scan(&count, &version); err != nil {
			return fmt.Errorf("数据库结构不匹配，请使用当前开发版的数据目录: %w", err)
		}
		if count != 1 || version < 1 || version > schemaVersion {
			return fmt.Errorf("数据库结构版本不支持: %d", version)
		}
		if version == 1 {
			if _, err = tx.Exec("ALTER TABLE workspace_sessions ADD COLUMN generation INTEGER NOT NULL DEFAULT 1; UPDATE app_schema SET version=2"); err != nil {
				return fmt.Errorf("升级项目授权结构失败: %w", err)
			}
		}
		if version < 3 {
			if _, err = tx.Exec(secretSchema + "UPDATE app_schema SET version=3"); err != nil {
				return fmt.Errorf("升级项目保险库存储失败: %w", err)
			}
		}
		if version < 4 {
			if _, err = tx.Exec(proxySchema + "UPDATE app_schema SET version=4"); err != nil {
				return fmt.Errorf("升级代理配置失败: %w", err)
			}
		}
		if version < 5 {
			if _, err = tx.Exec(kubeSchema + "UPDATE app_schema SET version=5"); err != nil {
				return fmt.Errorf("upgrade cluster bindings: %w", err)
			}
		}
		if version < 6 {
			if _, err = tx.Exec(kubeScaleSchema + "UPDATE app_schema SET version=6"); err != nil {
				return fmt.Errorf("upgrade cluster changes: %w", err)
			}
		}
		if version < 7 {
			if _, err = tx.Exec(fileResultSchema); err != nil {
				return fmt.Errorf("升级文件变更结果存储失败: %w", err)
			}
			if err = backfillFileResults(tx, aead); err != nil {
				return fmt.Errorf("迁移文件变更结果失败: %w", err)
			}
			if _, err = tx.Exec(`UPDATE file_uploads SET total_size=-2 WHERE total_size=-1
				AND NOT EXISTS(SELECT 1 FROM jobs WHERE idem_key=file_uploads.idem_key)
				AND NOT EXISTS(SELECT 1 FROM job_tombstones WHERE idem_key=file_uploads.idem_key);
				UPDATE app_schema SET version=7`); err != nil {
				return err
			}
		}
		if version < 8 {
			if _, err = tx.Exec(kubeMutationSchema + "UPDATE app_schema SET version=8"); err != nil {
				return fmt.Errorf("upgrade authorization receipts: %w", err)
			}
		}
		if version < 9 {
			if err = migrateKubePolicies(tx, aead); err != nil {
				return fmt.Errorf("upgrade cluster policies: %w", err)
			}
			if _, err = tx.Exec("UPDATE app_schema SET version=9"); err != nil {
				return err
			}
		}
		if _, err = decodePrivacy(tx.QueryRow("SELECT "+privacyColumns+" FROM app_privacy WHERE id=1"), aead); err != nil {
			return err
		}
	}
	return tx.Commit()
}
