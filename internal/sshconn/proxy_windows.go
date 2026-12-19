package sshconn

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func executable(info os.FileInfo) bool {
	return strings.EqualFold(filepath.Ext(info.Name()), ".exe")
}

func proxyDirectories(system string) string {
	return system + ";" + filepath.Join(system, "OpenSSH")
}

func localProxyPath(path string) bool {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || !filepath.IsLocal(path[3:]) ||
		!strings.EqualFold(filepath.Ext(path), ".exe") {
		return false
	}
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + "\\")
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_FIXED
}

func resolveProxy(name string) (string, error) {
	invalid := errors.New("Windows 代理仅支持本机 .exe 程序，请使用绝对路径或系统程序名")
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", invalid
	}
	// Never use the current directory, PATHEXT or the caller's PATH.
	if !filepath.IsAbs(name) {
		if !filepath.IsLocal(name) || filepath.Base(name) != name {
			return "", invalid
		}
		if filepath.Ext(name) == "" {
			name += ".exe"
		}
		if !strings.EqualFold(filepath.Ext(name), ".exe") {
			return "", invalid
		}
	} else if !localProxyPath(name) {
		return "", invalid
	}
	// A link must not change the program name checked by the command parser.
	resolved, err := findProxy(name, proxyDirectories(system))
	if err != nil {
		return "", err
	}
	if !localProxyPath(resolved) || !strings.EqualFold(filepath.Base(resolved), filepath.Base(name)) {
		return "", invalid
	}
	return resolved, nil
}

func proxyEnvironment(system, root string) []uint16 {
	vars := make([]string, 0, 6)
	for _, key := range []string{"APPDATA", "LOCALAPPDATA"} {
		if value := os.Getenv(key); value != "" {
			vars = append(vars, key+"="+value)
		}
	}
	vars = append(vars, "PATH="+proxyDirectories(system), "SystemRoot="+root)
	if profile := os.Getenv("USERPROFILE"); profile != "" {
		vars = append(vars, "USERPROFILE="+profile)
	}
	vars = append(vars, "WINDIR="+root)
	return utf16.Encode([]rune(strings.Join(vars, "\x00") + "\x00\x00"))
}

// Attach the process to the job at creation, before it can spawn children.
// The job handle itself is not inherited: closing it also covers app exit.
func launchProxy(p *ProxyProgram, job windows.Handle, stdin, stdout, stderr *os.File) (windows.Handle, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return 0, err
	}
	root, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return 0, err
	}
	dir, err := windows.UTF16PtrFromString(system)
	if err != nil {
		return 0, err
	}
	app, err := windows.UTF16PtrFromString(p.Path)
	if err != nil {
		return 0, err
	}
	line, err := windows.UTF16FromString(windows.ComposeCommandLine(append([]string{p.Path}, p.Args...)))
	if err != nil || len(line) > 32767 {
		return 0, windows.ERROR_INVALID_PARAMETER
	}
	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return 0, err
	}
	defer attrs.Delete()
	handles := [3]windows.Handle{windows.Handle(stdin.Fd()), windows.Handle(stdout.Fd()), windows.Handle(stderr.Fd())}
	for _, h := range handles {
		if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			return 0, err
		}
	}
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), unsafe.Sizeof(handles)); err != nil {
		return 0, err
	}
	// WinBase.h: ProcThreadAttributeValue(ProcThreadAttributeJobList, FALSE, TRUE, FALSE).
	const procThreadAttributeJobList = 0x0002000d
	if err := attrs.Update(procThreadAttributeJobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return 0, err
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.ProcThreadAttributeList = attrs.List()
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = handles[0], handles[1], handles[2]
	var pi windows.ProcessInformation
	env := proxyEnvironment(system, root)
	flags := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT)
	if err := windows.CreateProcess(app, &line[0], nil, nil, true, flags, &env[0], dir, &si.StartupInfo, &pi); err != nil {
		return 0, err
	}
	windows.CloseHandle(pi.Thread)
	return pi.Process, nil
}

func startProxy(p *ProxyProgram) (stream net.Conn, err error) {
	failure := errors.New("本机代理启动失败，请检查程序及权限")
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, failure
	}
	var input, output *os.File
	// Until the stream owns the handles, every setup failure rolls back here.
	defer func() {
		if stream == nil {
			windows.CloseHandle(job)
			if input != nil {
				input.Close()
			}
			if output != nil {
				output.Close()
			}
		}
	}()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return nil, failure
	}
	stdin, input, err := os.Pipe()
	if err != nil {
		return nil, failure
	}
	defer stdin.Close()
	output, stdout, err := os.Pipe()
	if err != nil {
		return nil, failure
	}
	defer stdout.Close()
	// Only the child ends and NUL may be inherited; stderr is never captured.
	for _, f := range []*os.File{input, output} {
		if err = windows.SetHandleInformation(windows.Handle(f.Fd()), windows.HANDLE_FLAG_INHERIT, 0); err != nil {
			return nil, failure
		}
	}
	stderr, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return nil, failure
	}
	defer stderr.Close()
	process, err := launchProxy(p, job, stdin, stdout, stderr)
	if err != nil {
		return nil, failure
	}

	// Anonymous Windows pipes have no socket deadlines. net.Pipe gives SSH
	// deadline and cancellation semantics without opening a TCP listener.
	client, bridge := net.Pipe()
	stop := sync.OnceFunc(func() { windows.CloseHandle(job) })
	var workers sync.WaitGroup
	workers.Go(func() {
		defer windows.CloseHandle(process)
		defer stop()
		windows.WaitForSingleObject(process, windows.INFINITE)
	})
	workers.Go(func() {
		defer input.Close()
		defer bridge.Close()
		defer stop()
		io.Copy(input, bridge)
	})
	workers.Go(func() {
		defer output.Close()
		defer bridge.Close()
		defer stop()
		io.Copy(bridge, output)
	})
	return &proxyStream{Conn: client, stop: func() {
		stop()
		workers.Wait()
	}}, nil
}
