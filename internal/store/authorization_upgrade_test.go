package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func TestAuthorizationUpgradePreservesLegacyScopeAndRollsBack(t *testing.T) {
	for _, version := range []int{7, 8} {
		t.Run(fmt.Sprintf("schema%d", version), func(t *testing.T) {
			for _, fail := range []bool{false, true} {
				t.Run(map[bool]string{false: "upgrade", true: "rollback"}[fail], func(t *testing.T) {
					dir := t.TempDir()
					aead, err := credential.Cipher(bytes.Repeat([]byte{8}, 32))
					if err != nil {
						t.Fatal(err)
					}
					s, err := Open(dir, aead)
					if err != nil {
						t.Fatal(err)
					}
					if err = s.SaveWorkspace(protocol.Workspace{ID: "ws", Name: "legacy"}); err != nil {
						t.Fatal(err)
					}
					legacy := []byte(`{"id":"legacy","workspace_id":"ws","context":"legacy","namespaces":["shop"],"read_policy":"auto","log_policy":"confirm","scale_enabled":true,"terminal_enabled":false}`)
					config := json.RawMessage(`{"Server":"https://cluster.example.test","Token":"private-fixture-token"}`)
					record, err := json.Marshal(map[string]json.RawMessage{"Binding": legacy, "Config": config})
					if err != nil {
						t.Fatal(err)
					}
					sealed := aead.Seal(nil, nil, record, kubeAAD("ws", "legacy"))
					if _, err := s.db.Exec("INSERT INTO kube_bindings(id,workspace_id,metadata,config_cipher) VALUES(?,?,?,?)", "legacy", "ws", legacy, sealed); err != nil {
						t.Fatal(err)
					}
					if version == 7 {
						if _, err := s.db.Exec("DROP TABLE kube_mutations"); err != nil {
							t.Fatal(err)
						}
					}
					if _, err := s.db.Exec("UPDATE app_schema SET version=?", version); err != nil {
						t.Fatal(err)
					}
					if fail {
						if _, err := s.db.Exec("DELETE FROM app_privacy"); err != nil {
							t.Fatal(err)
						}
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
					s, err = Open(dir, aead)
					if fail {
						if err == nil {
							s.Close()
							t.Fatal("invalid configuration accepted")
						}
						db, err := sql.Open("sqlite", filepath.Join(dir, "wingsh.db"))
						if err != nil {
							t.Fatal(err)
						}
						defer db.Close()
						var storedVersion, tables int
						if err := db.QueryRow("SELECT version FROM app_schema").Scan(&storedVersion); err != nil || storedVersion != version {
							t.Fatal("failed migration advanced version", storedVersion, err)
						}
						expectedTables := 0
						if version == 8 {
							expectedTables = 1
						}
						if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='kube_mutations'").Scan(&tables); err != nil || tables != expectedTables {
							t.Fatal("failed migration committed partial schema", tables, err)
						}
						var stored []byte
						if err := db.QueryRow("SELECT metadata FROM kube_bindings WHERE id='legacy'").Scan(&stored); err != nil || !bytes.Equal(stored, legacy) {
							t.Fatal("failed migration rewrote permissions", err)
						}
						if err := db.QueryRow("SELECT config_cipher FROM kube_bindings WHERE id='legacy'").Scan(&stored); err != nil || !bytes.Equal(stored, sealed) {
							t.Fatal("failed migration changed encrypted configuration", err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					defer s.Close()
					bindings, err := s.KubeBindings("ws")
					if err != nil || len(bindings) != 1 {
						t.Fatal(bindings, err)
					}
					b := bindings[0]
					if b.ScalePolicy != "confirm" || b.TerminalPolicy != "deny" || b.MutationPolicy != "deny" || b.ReadPolicy != "auto" || b.LogPolicy != "confirm" || len(b.Resources) != 0 || len(b.Namespaces) != 1 || b.Namespaces[0] != "shop" {
						t.Fatal("legacy scope expanded", b)
					}
					canonical, err := json.Marshal(b)
					if err != nil {
						t.Fatal(err)
					}
					var stored []byte
					if err := s.db.QueryRow("SELECT metadata FROM kube_bindings WHERE id='legacy'").Scan(&stored); err != nil || !bytes.Equal(stored, canonical) {
						t.Fatal("migration did not persist canonical policies", err)
					}
					got, err := s.KubeConfig("ws", "legacy")
					var upgraded map[string]json.RawMessage
					if err != nil || json.Unmarshal(got, &upgraded) != nil || !bytes.Equal(upgraded["Binding"], canonical) || !bytes.Equal(upgraded["Config"], config) {
						t.Fatal("migration changed credentials or left an old encrypted binding", err)
					}
					var storedVersion int
					if err := s.db.QueryRow("SELECT version FROM app_schema").Scan(&storedVersion); err != nil || storedVersion != schemaVersion {
						t.Fatal("migration did not advance schema", storedVersion, err)
					}
					for _, state := range []string{"pending", "unknown", "written"} {
						v := protocol.KubeMutation{ID: state, Query: protocol.KubeQuery{WorkspaceID: "ws", ClusterID: "legacy", Namespace: "shop", Resource: "configmaps", Version: "v1", Name: "settings", Operation: "update"}, State: state}
						if fresh, err := s.ReserveKubeMutation(v); err != nil || !fresh {
							t.Fatal(fresh, err)
						}
					}
					if err := s.Recover(); err != nil {
						t.Fatal(err)
					}
					for key, want := range map[string]string{"pending": "interrupted", "unknown": "unknown", "written": "written"} {
						got, err := s.KubeMutationReceipt("ws", key)
						if err != nil || got.State != want {
							t.Fatal("receipt recovery changed outcome", got, want, err)
						}
						if _, err := s.KubeMutationReceipt("other-project", key); err == nil {
							t.Fatal("receipt escaped workspace")
						}
					}
					// A body pointing at a different binding must not be accepted even
					// when the surrounding receipt row belongs to this workspace.
					bad := protocol.KubeMutation{ID: "written", Query: protocol.KubeQuery{WorkspaceID: "ws", ClusterID: "different"}, State: "written"}
					raw, _ := json.Marshal(bad)
					if _, err := s.db.Exec("UPDATE kube_mutations SET body=? WHERE id='written'", raw); err != nil {
						t.Fatal(err)
					}
					if _, err := s.KubeMutationReceipt("ws", "written"); err == nil {
						t.Fatal("substituted receipt binding accepted")
					}
				})
			}
		})
	}
}

func TestKubePolicyMigrationKeepsExplicitAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name, fields, scale, terminal, mutation string
		invalid                                 bool
	}{
		{"disabled", `"scale_enabled":false,"terminal_enabled":false`, "deny", "deny", "deny", false},
		{"enabled", `"scale_enabled":true,"terminal_enabled":true`, "confirm", "confirm", "deny", false},
		{"terminal_only", `"scale_enabled":false,"terminal_enabled":true`, "deny", "confirm", "deny", false},
		{"explicit", `"scale_enabled":false,"terminal_enabled":true,"scale_policy":"auto","terminal_policy":"deny","mutation_policy":"confirm","resources":["configmaps"]`, "auto", "deny", "confirm", false},
		{"invalid_policy", `"scale_enabled":true,"scale_policy":"sometimes"`, "", "", "", true},
		{"invalid_switch", `"terminal_enabled":"true"`, "", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{"id":"cluster","workspace_id":"ws","context":"demo","namespaces":["shop"],"read_policy":"auto","log_policy":"confirm",` + tc.fields + `}`)
			updated, err := migrateKubePolicyMetadata(raw)
			if tc.invalid {
				if err == nil {
					t.Fatal("accepted invalid stored permissions")
				}
				return
			}
			b, decodeErr := decodeBinding("ws", "cluster", updated)
			if err != nil || decodeErr != nil || b.ScalePolicy != tc.scale || b.TerminalPolicy != tc.terminal || b.MutationPolicy != tc.mutation || b.ReadPolicy != "auto" || b.LogPolicy != "confirm" || len(b.Namespaces) != 1 || b.Namespaces[0] != "shop" {
				t.Fatal("migration changed authorization", b, err, decodeErr)
			}
			if bytes.Contains(updated, []byte("scale_enabled")) || bytes.Contains(updated, []byte("terminal_enabled")) || tc.name == "explicit" && (len(b.Resources) != 1 || b.Resources[0] != "configmaps") {
				t.Fatal("migration left old fields or changed resource scope")
			}
		})
	}
}
