package sshconn

import (
	"os"
)

type AgentSocket struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Error string `json:"error,omitempty"`
}

// Discovery never signs or chooses a key. The desktop still requires an
// explicit socket and fingerprint selection before authenticating.
func DiscoverAgents() ([]AgentSocket, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	candidates := agentCandidates(home)
	seen := map[string]bool{}
	out := []AgentSocket{}
	for _, v := range candidates {
		if v.Path == "" || seen[v.Path] {
			continue
		}
		seen[v.Path] = true
		available, e := agentAvailable(v.Path)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			v.Error = e.Error()
			out = append(out, v)
			continue
		}
		if available {
			out = append(out, v)
		}
	}
	return out, nil
}
