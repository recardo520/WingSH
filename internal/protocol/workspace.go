package protocol

import "time"

type Workspace struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	LocalPath string   `json:"local_path,omitempty"`
	HostIDs   []string `json:"host_ids"`
}

type WorkspaceAccessParams struct {
	Directory string `json:"directory"`
}

// The request ID is a GUI decision target, never an authorization credential.
type WorkspaceAccessRequest struct {
	ID                   string    `json:"id"`
	SessionID            string    `json:"session_id"`
	Caller               string    `json:"caller"`
	Directory            string    `json:"directory"`
	SuggestedWorkspaceID string    `json:"suggested_workspace_id,omitempty"`
	ExpiresAt            time.Time `json:"expires_at"`
}

type WorkspaceAccessResult struct {
	State     string     `json:"state"`
	Workspace *Workspace `json:"workspace,omitempty"`
}
