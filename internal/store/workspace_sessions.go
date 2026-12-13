package store

import "database/sql"

// Only token hashes are persisted. Sessions bind through desktop-configured
// directories or an explicit desktop decision.
type WorkspaceSession struct {
	TokenHash, SessionID, Caller, WorkspaceID string
	Generation                                int64
	Revoked                                   bool
}

func (s *Store) WorkspaceSession(tokenHash string) (WorkspaceSession, error) {
	var v WorkspaceSession
	err := s.read.QueryRow("SELECT token_hash,session_id,caller,workspace_id,generation,revoked FROM workspace_sessions WHERE token_hash=?", tokenHash).Scan(&v.TokenHash, &v.SessionID, &v.Caller, &v.WorkspaceID, &v.Generation, &v.Revoked)
	if err == sql.ErrNoRows {
		return v, nil
	}
	return v, err
}

func (s *Store) SaveWorkspaceSession(v WorkspaceSession) error {
	// Every desktop grant has a new identity, including reauthorization of the
	// same token. Work admitted under an earlier grant must remain invalid.
	_, err := s.db.Exec(`INSERT INTO workspace_sessions(token_hash,session_id,caller,workspace_id,generation,revoked) VALUES(?,?,?,?,1,0)
 ON CONFLICT(token_hash) DO UPDATE SET session_id=excluded.session_id,caller=excluded.caller,workspace_id=excluded.workspace_id,generation=workspace_sessions.generation+1,revoked=0`, v.TokenHash, v.SessionID, v.Caller, v.WorkspaceID)
	return err
}

func (s *Store) RevokeWorkspaceSessions(workspace string) error {
	_, err := s.db.Exec("UPDATE workspace_sessions SET revoked=1 WHERE workspace_id=?", workspace)
	return err
}
