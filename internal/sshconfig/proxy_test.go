package sshconfig

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestProxyOrder(t *testing.T) {
	for _, tc := range []struct {
		first, second, jump string
		proxy               bool
	}{
		{"ProxyJump none", "ProxyCommand helper %h", "", false},
		{"ProxyCommand NONE", "ProxyJump via", "", false},
		{"ProxyJump via", "ProxyCommand helper %h", "via", false},
		{"ProxyCommand=helper --key=abc %h", "ProxyJump via", "", true},
	} {
		c, e := Parse("Host *\n "+tc.first+"\nHost prod\n "+tc.second+"\n", "/tmp", "user")
		if e != nil || len(c) != 1 || !c[0].Supported || c[0].HasProxy != tc.proxy || c[0].Jump != tc.jump || len(c[0].Warnings) != 1 || c[0].RouteLine != 2 {
			t.Fatal(tc, c, e)
		}
		b, _ := json.Marshal(c)
		if strings.Contains(string(b), "helper") {
			t.Fatal("command leaked")
		}
	}
}
func TestProxyArgs(t *testing.T) {
	a, e := ProxyArgs(`helper --name="two words" %r@%h:%p "%n" %%`, "db", 222, "dev", "alias%h")
	if e != nil || !slices.Equal(a, []string{"helper", "--name=two words", "dev@db:222", "alias%h", "%"}) {
		t.Fatal(a, e)
	}
	for _, command := range []string{"helper %z", "helper %n", "%h arg", "helper %", "helper $(x)", "sh -c x", "./helper", "helper --token=test", "helper | other", "helper >file", "helper $HOME"} {
		if _, e := ProxyArgs(command, "db", 22, "u", ""); e == nil {
			t.Fatal(command)
		}
	}
}

func TestProxyWindowsTokenization(t *testing.T) {
	want := []string{`C:\Program Files (x86)\代理\helper.exe`, `--config=C:\a b\proxy.json`, "", "%h"}
	for _, command := range []string{
		`"C:\Program Files (x86)\代理\helper.exe" --config="C:\a b\proxy.json" "" %h`,
		`"C:\\Program Files (x86)\\代理\\helper.exe" --config="C:\\a b\\proxy.json" "" %h`,
	} {
		got, err := tokenize(command, false, true)
		if err != nil || !slices.Equal(got, want) {
			t.Fatal(got, err)
		}
	}
}
