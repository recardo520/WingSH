package store

import (
	"encoding/json"
	"wingsh/internal/protocol"
)

type SSHSource struct {
	HostID   string `json:"host_id"`
	Path     string `json:"path"`
	Alias    string `json:"alias"`
	Baseline string `json:"baseline"`
}

func (s *Store) SSHSources(path string) ([]SSHSource, error) {
	rows, e := s.read.Query("SELECT body FROM ssh_imports WHERE source_path=? ORDER BY alias", path)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	items := []SSHSource{}
	for rows.Next() {
		var b []byte
		var v SSHSource
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &v); e != nil {
			return nil, e
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
func SSHConnectionDigest(h protocol.Host) string {
	v, _ := protocol.Digest(struct {
		Address                                                   string
		Port                                                      int
		User, AuthMethod, PrivateKeyPath, AgentSocket, JumpHostID string
	}{h.Address, h.Port, h.User, h.AuthMethod, h.PrivateKeyPath, h.AgentSocket, h.JumpHostID})
	if h.ProxyVersion != "" {
		v, _ = protocol.Digest([]string{v, h.ProxyVersion})
	}
	return v
}
