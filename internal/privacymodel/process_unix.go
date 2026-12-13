//go:build !windows

package privacymodel

import "os/exec"

func configureWorker(cmd *exec.Cmd) {}
