//go:build !windows

package platform

import "os/exec"

func BackgroundCommand(*exec.Cmd) {}
