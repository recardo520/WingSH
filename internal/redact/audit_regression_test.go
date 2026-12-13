package redact

import (
	"strings"
	"testing"
	"wingsh/internal/protocol"
)

func TestOperationalTextDoesNotPolluteKnownIndex(t *testing.T) {
	e := New(ruleConfig(), nil)
	for _, input := range []string{"PWD=/home/ubuntu/app", `PWD="/home/ubuntu/app"`, "Basic authentication", "Basic configuration", "Basic usage", "go.work Main.java .env.local", "os.Open errors.New logger.Info", "Linux 5.15.0.91", "nginx/1.24.0.1", "version=1.2.3.4-rc1"} {
		got, report := e.TextWithReport(input)
		e.Map.CommitDetections(report)
		if got != input {
			t.Errorf("operational text masked: %q => %q", input, got)
		}
	}
	for _, input := range []string{"/home/ubuntu/app", "authentication", "configuration"} {
		if got := e.Text(input); got != input {
			t.Fatal("ordinary value learned as secret", got)
		}
	}
	for _, input := range []string{"pwd=fixture-password-A93", "DB_PWD=/private/password", "Authorization: Basic authentication", "Basic cm9vdDpyb290", "Basic dXNlcjpwYXNz", "Basic secret123", "https://Main.internal/path", "https://go.internal/", "server_name service.internal;", "remote=10.0.0.1"} {
		if got := e.Text(input); got == input {
			t.Errorf("credential/endpoint unprotected: %q", input)
		}
	}
}

func TestHostMetadataAndReferencedNetworkKeepBoundaries(t *testing.T) {
	config := ruleConfig()
	config.HideHostMeta = true
	for _, user := range []string{"root", "git", "app"} {
		e := New(config, nil).WithHost(protocol.Host{User: user})
		input := "chroot github apply"
		if got := e.Error(protocol.Fail("FIXTURE", input), e.Hidden(protocol.Host{User: user})).Message; got != input {
			t.Fatalf("metadata split normal words: %q", got)
		}
		if got := e.Text("user=" + user); strings.Contains(got, "user="+user) {
			t.Fatal("standalone metadata exposed", got)
		}
	}
	e := New(ruleConfig(), nil)
	_, report := e.TextWithReport("10.0.0.1")
	e.Map.CommitDetections(report)
	e.Map.CommitRestores([]string{report.Hits[0].Alias})
	if spans := e.knownSpans("10.0.0.10"); len(spans) != 0 {
		t.Fatal("referenced IP split longer IP", spans)
	}
	_, report = e.TextWithReport("TOKEN=fixture-secret-A93")
	e.Map.CommitDetections(report)
	e.Map.CommitRestores([]string{report.Hits[0].Alias})
	if got := e.Text("prefixfixture-secret-A93suffix"); strings.Contains(got, "fixture-secret-A93") {
		t.Fatal("referenced credential reflection leaked", got)
	}
}

func TestWrappedScreenKeepsBearerSeparatorSpaces(t *testing.T) {
	e := New(ruleConfig(), nil)
	s := protocol.TerminalScreen{Lines: []string{"Bearer   ", "fictional-token-A93", "next normal line   "}, Wrapped: []bool{true, false, false}}
	got := e.Screen(s)
	if strings.Contains(strings.Join(got.Lines, "\n"), "fictional-token-A93") || len(got.Lines) != 3 || !strings.HasPrefix(got.Lines[2], "next normal line") {
		t.Fatal("soft wrap leaked token or shifted rows", got.Lines)
	}
}

func TestCredentialEvidenceUpgradesPriorHostMetadata(t *testing.T) {
	config := ruleConfig()
	config.HideHostMeta = true
	e := New(config, nil).WithHost(protocol.Host{User: "fixture-user-A93"})
	_, report := e.TextWithReport("user=fixture-user-A93")
	e.Map.CommitDetections(report)
	_, report = e.TextWithReport("PASSWORD=fixture-user-A93")
	e.Map.CommitDetections(report)
	e.Config.HideHostMeta = false
	e.HiddenExtras = nil
	if got := e.Text("fixture-user-A93"); got == "fixture-user-A93" {
		t.Fatal("metadata switch disabled a proven credential")
	}
}

func TestAgentlessEvidenceProjectionPreservesPrivateSource(t *testing.T) {
	config := ruleConfig()
	config.HideHostMeta = true
	host := protocol.Host{Address: "192.0.2.74", User: "fixture-private-user"}
	e := New(config, nil)
	message := "target=192.0.2.74 user=fixture-private-user PASSWORD=fixture-secret-A93"
	job := protocol.Job{
		FileApply:    &protocol.FileApply{Path: "/etc/config", Metadata: &protocol.FileMetadata{UID: 123, GID: 456, Mode: 0600}},
		ExecEvidence: &protocol.ExecEvidence{Supervisor: "ssh", Message: message},
		FileEvidence: &protocol.FileEvidence{State: "unknown", Message: message},
	}
	got := e.Job(job, host)
	if got.FileApply.Metadata != nil {
		t.Fatal("host metadata leaked", got.FileApply.Metadata)
	}
	for _, text := range []string{got.ExecEvidence.Message, got.FileEvidence.Message} {
		for _, secret := range []string{host.Address, host.User, "fixture-secret-A93"} {
			if strings.Contains(text, secret) {
				t.Fatal("evidence leaked", text)
			}
		}
	}
	if job.ExecEvidence.Message != message || job.FileEvidence.Message != message || job.FileApply.Metadata == nil {
		t.Fatal("projection mutated protected source")
	}
}
