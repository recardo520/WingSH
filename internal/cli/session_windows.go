//go:build windows

package cli

import (
	"os"

	"wingsh/internal/platform"
)

func checkSessionPermissions(path string, _ os.FileInfo) error {
	// Windows does not represent DACL privacy in FileMode. Restrict an existing
	// session before reading it, as well as new session files before writing.
	return secureSessionPath(path, false)
}
func secureSessionPath(path string, directory bool) error {
	return platform.RestrictPrivatePath(path, directory)
}
