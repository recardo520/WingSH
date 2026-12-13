package buildinfo

import "wingsh/internal/protocol"

// Build tooling injects the same source digest into the desktop and CLI.
var ID = "development"

type Info struct {
	AppVersion      string `json:"app_version"`
	ProtocolVersion string `json:"protocol_version"`
	BuildID         string `json:"build_id"`
}

func Current() Info { return Info{protocol.AppVersion, protocol.Version, ID} }
