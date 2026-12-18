package protocol

const PendingCapability = "pending-v1"

// PendingItem is a discovery projection, never a handle for resuming control.
// Do not embed live objects: they can contain credentials, input or command data.
type PendingItem struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	State       string `json:"state"`
	HostID      string `json:"host_id,omitempty"`
	Environment string `json:"environment,omitempty"`
}
