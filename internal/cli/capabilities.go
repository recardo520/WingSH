package cli

import (
	"slices"
	"time"

	"wingsh/internal/protocol"
)

// Verify the advertised execution contract before submitting an operation.
func (c *cli) requireCapability(capability string) error {
	var status struct {
		Capabilities []string `json:"capabilities"`
	}
	if err := c.call("status", nil, &status, 10*time.Second); err != nil {
		return err
	}
	if !slices.Contains(status.Capabilities, capability) {
		return protocol.Fail("CAPABILITY_UNSUPPORTED", "Desktop requires capability "+capability+". Update Desktop and its CLI together")
	}
	return nil
}
