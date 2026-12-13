package protocol

type ReportParams struct {
	JobIDs      []string `json:"job_ids,omitempty"`
	WorkspaceID string   `json:"workspace_id,omitempty"`
	ID          string   `json:"id,omitempty"`
	After       int      `json:"after,omitempty"`
}

type ReportPage struct {
	ModelPartial    bool   `json:"model_partial,omitempty"`
	PrivacyRevision int64  `json:"-"`
	PrivacyEpoch    uint64 `json:"-"`
	ID              string `json:"id"`
	Mode            string `json:"mode"`
	Text            string `json:"text"`
	NextAfter       int    `json:"next_after"`
	HasMore         bool   `json:"has_more"`
	Truncated       bool   `json:"truncated"`
	Redacted        bool   `json:"redacted"`
}
