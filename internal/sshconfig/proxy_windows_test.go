package sshconfig

import (
	"slices"
	"testing"
)

func TestProxyWindowsImport(t *testing.T) {
	command := `"C:\Program Files (x86)\代理\proxy.EXE" --host=%h --config "D:\my settings\config" %p`
	c, err := Parse("Host demo\r\n HostName db.test\r\n ProxyCommand "+command+"\r\n", `C:\Users\dev`, "dev")
	if err != nil || len(c) != 1 || !c[0].Supported || !c[0].HasProxy || c[0].ProxyCommand != command {
		t.Fatal(c, err)
	}
	args, err := ProxyArgs(c[0].ProxyCommand, c[0].Address, c[0].Port, c[0].User, c[0].Alias)
	if err != nil || !slices.Equal(args, []string{`C:\Program Files (x86)\代理\proxy.EXE`, "--host=db.test", "--config", `D:\my settings\config`, "22"}) {
		t.Fatal(args, err)
	}
	// An invalid local program must never be interpreted as a direct route.
	c, err = Parse("Host demo\n ProxyCommand n\\one\n", `C:\Users\dev`, "dev")
	if err != nil || len(c) != 1 || c[0].Supported || !c[0].HasProxy {
		t.Fatal("lost proxy route", c, err)
	}
	for _, program := range []string{`C:\Windows\System32\CMD.EXE`, "PowerShell.ExE", "wscript.exe", "helper.bat", "helper.cmd", "helper.ps1", `.\helper.exe`, `C:helper.exe`, `\\server\share\proxy.exe`, `//server/share/proxy.exe`, `\\.\pipe\helper.exe`, `C:\helper:stream.exe`, `C:\NUL.exe`} {
		if _, err := ProxyArgs(program+" %h", "db", 22, "dev", "db"); err == nil {
			t.Errorf("unexpectedly accepted %q", program)
		}
	}
}
