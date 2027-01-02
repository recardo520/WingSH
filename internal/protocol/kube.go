package protocol

const KubeOpsCapability = "k8s-ops-v1"
const KubeCapability = "k8s-read-v1"
const KubePolicyCapability = "k8s-policy-v2"
const KubeResourceCapability = "k8s-resources-v1"

// Desktop-only picker state. Never persist paths or accept these via Agent RPC.
type KubeSource struct {
	Path         string `json:"path"`
	Context      string `json:"context,omitempty"`
	ConfigDigest string `json:"config_digest,omitempty"`
	CA           string `json:"ca,omitempty"`
	Cert         string `json:"cert,omitempty"`
	Key          string `json:"key,omitempty"`
	Token        string `json:"token,omitempty"`
	TrustExec    bool   `json:"trust_exec,omitempty"`
	ExecReview   string `json:"exec_review,omitempty"`
}

// Preview describes required file roles, not referenced paths or credentials.
type KubeContext struct {
	Exec              *KubeExecReview `json:"exec,omitempty"`
	Name              string          `json:"name"`
	Cluster           string          `json:"cluster"`
	User              string          `json:"user"`
	Namespace         string          `json:"namespace"`
	Server            string          `json:"server"`
	CA                string          `json:"ca"`
	Auth              string          `json:"auth"`
	Blocked           string          `json:"blocked,omitempty"`
	Files             []string        `json:"files,omitempty"`
	ClientFingerprint string          `json:"client_fingerprint,omitempty"`
}

type KubeExecReview struct {
	Program     string   `json:"program"`
	Args        []string `json:"args"`
	Environment []string `json:"environment"`
	Digest      string   `json:"digest"`
}

type KubePreview struct {
	Digest   string        `json:"digest"`
	Contexts []KubeContext `json:"contexts"`
}

type KubeBinding struct {
	ID             string   `json:"id"`
	WorkspaceID    string   `json:"workspace_id"`
	Context        string   `json:"context"`
	Namespaces     []string `json:"namespaces"`
	ReadPolicy     string   `json:"read_policy"`
	ScalePolicy    string   `json:"scale_policy"`
	TerminalPolicy string   `json:"terminal_policy"`
	MutationPolicy string   `json:"mutation_policy"`
	Resources      []string `json:"resources,omitempty"`
	LogPolicy      string   `json:"log_policy"`
}

type KubeQuery struct {
	Group       string `json:"group,omitempty"`
	Version     string `json:"version,omitempty"`
	Name        string `json:"name,omitempty"`
	Operation   string `json:"operation,omitempty"`
	Control     bool   `json:"control,omitempty"`
	PageToken   string `json:"page_token,omitempty"`
	WorkspaceID string `json:"workspace_id"`
	ClusterID   string `json:"cluster_id"`
	Namespace   string `json:"namespace"`
	Resource    string `json:"resource"`
	Pod         string `json:"pod,omitempty"`
	Container   string `json:"container,omitempty"`
}

type KubeResource struct {
	Kind            string   `json:"kind,omitempty"`
	UID             string   `json:"uid,omitempty"`
	ResourceVersion string   `json:"resource_version,omitempty"`
	Revision        string   `json:"revision,omitempty"`
	Name            string   `json:"name"`
	State           string   `json:"state"`
	Ready           int      `json:"ready"`
	Desired         int      `json:"desired"`
	Containers      []string `json:"containers,omitempty"`
}
type KubeResult struct {
	NextPageToken string         `json:"next_page_token,omitempty"`
	ClusterID     string         `json:"cluster_id"`
	Namespace     string         `json:"namespace"`
	Resource      string         `json:"resource"`
	Items         []KubeResource `json:"items"`
	Text          string         `json:"text,omitempty"`
	Truncated     bool           `json:"truncated"`
}

type KubeReview struct {
	Diff       string    `json:"diff,omitempty"`
	ID         string    `json:"id"`
	Caller     string    `json:"caller"`
	Context    string    `json:"context"`
	Query      KubeQuery `json:"query"`
	Action     string    `json:"action,omitempty"`
	Identity   string    `json:"identity,omitempty"`
	Deployment string    `json:"deployment,omitempty"`
	Before     int       `json:"before"`
	Desired    int       `json:"desired"`
	Session    string    `json:"session,omitempty"`
	ExpiresAt  string    `json:"expires_at"`
}

type KubeMutationRequest struct {
	Query  KubeQuery `json:"query"`
	Key    string    `json:"key"`
	Object string    `json:"object,omitempty"`
}

type KubeMutation struct {
	ID       string    `json:"id"`
	Query    KubeQuery `json:"query"`
	Digest   string    `json:"digest"`
	State    string    `json:"state"`
	UID      string    `json:"uid,omitempty"`
	Version  string    `json:"resource_version,omitempty"`
	Readback string    `json:"readback,omitempty"`
}

type KubeScaleRequest struct {
	WorkspaceID string `json:"workspace_id"`
	ClusterID   string `json:"cluster_id"`
	Namespace   string `json:"namespace"`
	Deployment  string `json:"deployment"`
	Replicas    *int   `json:"replicas"`
	Key         string `json:"key"`
}

type KubeScale struct {
	Readback   string `json:"readback,omitempty"`
	ID         string `json:"id"`
	ClusterID  string `json:"cluster_id"`
	Namespace  string `json:"namespace"`
	Deployment string `json:"deployment"`
	Desired    int    `json:"desired"`
	State      string `json:"state"`
	Before     *int   `json:"before,omitempty"`
	Ready      *int   `json:"ready,omitempty"`
	Converged  bool   `json:"converged"`
}

type KubeStreamRequest struct {
	Columns     int    `json:"columns,omitempty"`
	Rows        int    `json:"rows,omitempty"`
	WorkspaceID string `json:"workspace_id"`
	ID          string `json:"id"`
	Action      string `json:"action"`
	After       uint64 `json:"after,omitempty"`
	Input       string `json:"input,omitempty"`
	Sequence    uint64 `json:"sequence,omitempty"`
}

type KubeStream struct {
	// Desktop-only, regenerated from projected cells. Never return the remote byte stream.
	Frame     string    `json:"frame,omitempty"`
	Columns   int       `json:"columns,omitempty"`
	Rows      int       `json:"rows,omitempty"`
	ID        string    `json:"id"`
	Query     KubeQuery `json:"query"`
	Caller    string    `json:"caller"`
	State     string    `json:"state"`
	Owner     string    `json:"owner"`
	Text      string    `json:"text,omitempty"`
	NextAfter uint64    `json:"next_after"`
	Sequence  uint64    `json:"sequence"`
	Truncated bool      `json:"truncated"`
	Gap       bool      `json:"gap"`
}
