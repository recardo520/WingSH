package platform

import (
	"os/exec"
)

func StartupError(message string) error {
	return exec.Command("/usr/bin/osascript", "-e", `on run argv
  display alert "WingSH 启动失败" message (item 1 of argv) as critical buttons {"好"} default button "好"
end run`, message).Run()
}
