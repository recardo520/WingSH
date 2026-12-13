package platform

import "os/exec"

func StartupError(message string) error {
	return exec.Command("zenity", "--error", "--title=WingSH 启动失败", "--text="+message).Run()
}
