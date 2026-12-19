package sshconn

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestProxyWindowsLookup(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", dir)
	name := "wingsh-untrusted-test-proxy.exe"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{name, `.\` + name, `\\server\share\proxy.exe`, `\\.\pipe\foo.exe`, filepath.Join(dir, "helper.cmd")} {
		if _, err := resolveProxy(path); err == nil {
			t.Fatalf("unsafe lookup accepted %s", path)
		}
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	if path, err := resolveProxy("whoami"); err != nil || !strings.EqualFold(path, filepath.Join(system, "whoami.exe")) {
		t.Fatal(path, err)
	}
}

var proxyTestArgs = []string{"", "two words", `arg"with quote`, `D:\空 格\`}

// Report live process IDs and block until the parent test explicitly closes
// the stream or asks the proxy to exit while its descendant is still running.
func TestProxyTreeHelper(t *testing.T) {
	if len(os.Args) < 4 || os.Args[2] != "--" {
		return
	}
	if os.Args[3] == "child" {
		time.Sleep(45 * time.Second)
		return
	}
	if !slices.Equal(os.Args[4:], proxyTestArgs) {
		t.Fatal("argument boundaries changed")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestProxyTreeHelper$", "--", "child")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stderr, "must not enter stdout")
	fmt.Fprintln(os.Stdout, os.Getpid(), cmd.Process.Pid)
	io.ReadFull(os.Stdin, make([]byte, 1))
	os.Exit(0)
}

func TestProxyWindowsReapTree(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"close", "exit"} {
		t.Run(action, func(t *testing.T) {
			args := append([]string{"-test.run=^TestProxyTreeHelper$", "--", action}, proxyTestArgs...)
			stream, err := startProxy(&ProxyProgram{Path: exe, Args: args})
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			if err := stream.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var pids [2]uint32
			if _, err := fmt.Fscanln(bufio.NewReader(stream), &pids[0], &pids[1]); err != nil {
				t.Fatal(err)
			}
			var handles [2]windows.Handle
			for i, pid := range pids {
				h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
				if err != nil {
					t.Fatal(err)
				}
				defer windows.CloseHandle(h)
				handles[i] = h
			}
			if action == "exit" {
				if _, err := stream.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
			} else if err := stream.Close(); err != nil {
				t.Fatal(err)
			}
			for i, h := range handles {
				if state, err := windows.WaitForSingleObject(h, 5000); err != nil || state != windows.WAIT_OBJECT_0 {
					t.Fatalf("pid %d not reaped: %d %v", pids[i], state, err)
				}
			}
		})
	}
}
