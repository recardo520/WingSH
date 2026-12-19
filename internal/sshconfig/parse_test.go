package sshconfig

import (
	"strings"
	"testing"
)

func TestSafeSubsetFirstValuesAndNegation(t *testing.T) {
	c, e := Parse("Host jump\n HostName 192.0.2.3\n User root\nHost app alias\n HostName 'app.example.test'\n ProxyJump jump\n IdentityFile ~/.ssh/id_test\nHost * !jump\n User developer\n Port 2222\nHost *\n Port 22\n", "/home/test", "local")
	if e != nil {
		t.Fatal(e)
	}
	if len(c) != 3 {
		t.Fatal(c)
	}
	for _, v := range c {
		if v.Alias == "app" && (v.Port != 2222 || v.User != "developer" || v.Jump != "jump" || v.IdentityFile != "/home/test/.ssh/id_test") {
			t.Fatal(v)
		}
		if v.Alias == "jump" && (v.User != "root" || v.Port != 22) {
			t.Fatal(v)
		}
	}
	for _, command := range []string{"Match exec 'touch /tmp/never'", "Include other"} {
		if _, e = Parse(command, "/home/test", "u"); e == nil {
			t.Fatal("unsupported accepted")
		}
	}
	c, e = Parse("Host app\n ProxyCommand helper %h | other\n", "/home/test", "u")
	if e != nil || len(c) != 1 || c[0].Supported {
		t.Fatal(c, e)
	}
	c, e = Parse("Host app\n IdentityFile ~/.ssh/%h\n", "/home/test", "u")
	if e != nil || c[0].Supported {
		t.Fatal(c, e)
	}
	if _, e = Parse(strings.Repeat("x", (1<<20)+1), "/home/test", "u"); e == nil {
		t.Fatal("unbounded config")
	}
}

func TestIdentityFilesAccumulateAcrossBlocksAndNoneIgnoresCase(t *testing.T) {
	items, e := Parse("Host app\n IdentityFile /test/key1\n ProxyJump NONE\nHost *\n IdentityFile /test/key2\n", "/test", "user")
	if e != nil || len(items) != 1 || items[0].Supported || items[0].Jump != "" {
		t.Fatal(items, e)
	}
}

func TestCompatibleLocalMultiplexOptionsAllowImportWhileEnvAndForwardBlock(t *testing.T) {
	text := strings.Join([]string{
		"Host *",
		" ControlMaster auto",
		" ControlPath ~/.ssh/cm-%r@%h:%p",
		" ControlPersist 10m",
		" HashKnownHosts yes",
		" VisualHostKey no",
		" ConnectionAttempts 3",
		" BatchMode yes",
		" ForwardX11 no",
		"Host ok",
		" HostName 192.0.2.10",
		"Host with-sendenv",
		" HostName 192.0.2.11",
		" SendEnv LANG LC_*",
		"Host with-setenv",
		" HostName 192.0.2.12",
		" SetEnv FOO=bar",
		"Host with-x11",
		" HostName 192.0.2.13",
		" ForwardX11 yes",
		"Host with-strict",
		" HostName 192.0.2.14",
		" StrictHostKeyChecking no",
	}, "\n") + "\n"
	items, err := Parse(text, "/home/test", "ops")
	if err != nil {
		t.Fatal(err)
	}
	byAlias := map[string]Candidate{}
	for _, item := range items {
		byAlias[item.Alias] = item
	}
	ok := byAlias["ok"]
	if !ok.Supported || len(ok.Warnings) < 8 {
		t.Fatalf("expected local mux/display options to warn without blocking: %+v", ok)
	}
	for _, blocked := range []string{"with-sendenv", "with-setenv", "with-x11", "with-strict"} {
		if item := byAlias[blocked]; item.Supported {
			t.Fatalf("expected %s to remain blocked: %+v", blocked, item)
		}
	}
}
