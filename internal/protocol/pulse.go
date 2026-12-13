package protocol

import "time"

type PulseParams struct {
	ConnectionID string `json:"connection_id"`
	WorkspaceID  string `json:"workspace_id,omitempty"`
}
type Pulse struct {
	ModelPartial    bool      `json:"model_partial,omitempty"`
	HostID          string    `json:"host_id"`
	State           string    `json:"state"`
	SampledAt       time.Time `json:"sampled_at"`
	Text            string    `json:"text,omitempty"`
	Message         string    `json:"message,omitempty"`
	Redacted        bool      `json:"redacted,omitempty"`
	PrivacyRevision int64     `json:"-"`
	PrivacyEpoch    uint64    `json:"-"`
}
