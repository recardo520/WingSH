//go:build darwin || linux

package sshconn

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

const proxyPath = "/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin"

func resolveProxy(name string) (string, error) { return findProxy(name, proxyPath) }

func executable(info os.FileInfo) bool { return info.Mode()&0111 != 0 }

func startProxy(p *ProxyProgram) (net.Conn, error) {
	failure := errors.New("本机代理启动失败，请检查程序及权限")
	// Keep the SSH byte stream separate from stderr. A socket pair also gives
	// SSH real deadline and close semantics, without background copy loops.
	syscall.ForkLock.RLock()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(pair[0])
		unix.CloseOnExec(pair[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, failure
	}
	parent := os.NewFile(uintptr(pair[0]), "proxy-local")
	child := os.NewFile(uintptr(pair[1]), "proxy-child")
	defer child.Close()
	stream, err := net.FileConn(parent)
	parent.Close()
	if err != nil {
		return nil, failure
	}
	cmd := exec.Command(p.Path, p.Args...)
	cmd.Stdin, cmd.Stdout = child, child
	// nil stderr goes directly to the null device; never buffer or log it.
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + proxyPath, "HOME=" + os.Getenv("HOME"), "LANG=C"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err = cmd.Start(); err != nil {
		stream.Close()
		return nil, failure
	}
	done := make(chan struct{})
	go func() {
		// Exit status is not sent to clients; EOF is handled by the SSH transport.
		_ = cmd.Wait()
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		close(done)
	}()
	return &proxyStream{Conn: stream, stop: func() {
		select {
		case <-done:
			return
		default:
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}}, nil
}
