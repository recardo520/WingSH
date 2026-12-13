package redact

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"wingsh/internal/filepatch"
	"wingsh/internal/protocol"
)

func TestEmptyCredentialsPreserveFollowingConfiguration(t *testing.T) {
	config := ruleConfig()
	for _, input := range []string{
		"API_KEY=\nPORT=8080\n",
		"password:\n  host: db\n",
		"secret:\n  enabled: true\n",
		"TOKEN \t= \t\nTIMEOUT=30\n",
		"\"password\":\n  \"host\": db\n",
	} {
		e := New(config, nil)
		got, report := e.TextWithReport(input)
		e.Map.CommitDetections(report)
		if got != input || len(report.Hits) != 0 {
			t.Fatalf("empty field consumed configuration: %q => %q", input, got)
		}
		if got := e.Text("PORT=8080 host: enabled:"); got != "PORT=8080 host: enabled:" {
			t.Fatal("ordinary configuration polluted known values", got)
		}
	}
	e := New(config, nil)
	input := "API_KEY=\nPASSWORD=fixture-password-A93\nPORT=8080\n"
	safe := e.Text(input)
	if !strings.HasPrefix(safe, "API_KEY=\nPASSWORD=") || strings.Contains(safe, "fixture-password-A93") || !strings.HasSuffix(safe, "\nPORT=8080\n") {
		t.Fatal("adjacent actual credential lost protection or framing", safe)
	}
	for _, input := range []string{"{\"password\":\n  \"dev\",\"port\":8080}\n", "'password':\n  'dev'\n"} {
		e := New(config, nil)
		safe := e.Text(input)
		if strings.Contains(safe, "dev") || !strings.Contains(safe, "\n") {
			t.Fatal("quoted multiline scalar lost protection or framing", safe)
		}
		if restored, _, err := e.Map.Restore(safe, "", 4096); err != nil || restored != input {
			t.Fatal("quoted scalar no longer round-trips", restored, err)
		}
	}
}

func TestAmbiguousDomainsRequireEndpointEvidence(t *testing.T) {
	for _, input := range []string{
		"user.id order.id pod.name app.name app.run db.open file.read cache.save",
		"git.push svc.start req.host res.data test.case log.info cfg.map foo.bar",
		"System.Net System.IO java.io asyncio.run id_rsa.pub main.java",
		"file=widget.run /src/main.java:42",
		"https://app.run/health host=app.run hostname: user.id server_name app.name;",
		"app.run:443 api.example.io edge-service.run github.com docker.io company.io customer.net",
	} {
		e := New(ruleConfig(), nil)
		safe, report := e.TextWithReport(input)
		e.Map.CommitDetections(report)
		if safe != input || e.Text(input) != input {
			t.Fatalf("identifier masked or learned: %q => %q", input, safe)
		}
	}
	for _, input := range []string{
		"https://app.internal/health", "host=db.internal", "hostname: db.corp", "server_name app.lan;",
		"db.internal:443", "db.internal", "https://internal_gateway/health",
	} {
		e := New(ruleConfig(), nil)
		if safe := e.Text(input); safe == input {
			t.Fatalf("endpoint evidence ignored: %q", input)
		} else if restored, _, err := e.Map.Restore(safe, "", 4096); err != nil || restored != input {
			t.Fatal("endpoint no longer usable", input, restored, err)
		}
	}
	config := ruleConfig()
	config.CustomTerms = []string{"app.run"}
	if safe := New(config, nil).Text("app.run"); safe == "app.run" {
		t.Fatal("ambiguity exception overrode an explicit sensitive term")
	}
}

func TestCommonHostMetadataKeepsOperationalUsesAfterDeliveryAndRestore(t *testing.T) {
	for _, value := range []string{"root", "ubuntu", "git", "app", "deploy", "/tmp", "/var/tmp"} {
		t.Run(value, func(t *testing.T) {
			config := ruleConfig()
			config.HideHostMeta = true
			h := protocol.Host{User: value}
			e := New(config, nil).WithHost(h)
			e.HostID = "fixture"
			input := "root /var/www/html;\ngit status\nowner=" + value + "\npath=" + value + "/config\n"
			if safe := e.Text(input); safe != input {
				t.Fatal("generic system metadata damaged operational text", safe)
			}
			safe, report := e.TextWithReport("user=" + value)
			if safe == "user="+value || len(report.Hits) != 1 {
				t.Fatal("explicit identity field unprotected", safe)
			}
			e.Map.CommitDetections(report)
			outcome, err := e.Map.RestoreWithReport(safe, "fixture", 4096, config, false)
			if err != nil || outcome.Text != "user="+value {
				t.Fatal("identity alias unusable", outcome, err)
			}
			e.Map.CommitRestores(outcome.Aliases)
			if safe := e.Text(input); safe != input {
				t.Fatal("known/reference index bypassed identity context", safe)
			}
			if projected := e.Host(h); projected.User != "" {
				t.Fatal("structured metadata unprotected", projected)
			}
			// A common username used as an actual password must remain a secret.
			_, report = e.TextWithReport("PASSWORD=" + value)
			e.Map.CommitDetections(report)
			if safe := e.Text("PASSWORD=" + value); safe == "PASSWORD="+value {
				t.Fatal("identity context exemption defeated credentials")
			}
		})
	}
	config := ruleConfig()
	config.HideHostMeta = true
	e := New(config, nil).WithHost(protocol.Host{User: "alice-fixture-team"})
	if e.Text("owner=alice-fixture-team") == "owner=alice-fixture-team" {
		t.Fatal("identifying username escaped protection")
	}
	config.CustomTerms = []string{"root"}
	if New(config, nil).WithHost(protocol.Host{User: "root"}).Text("root /var/www") == "root /var/www" {
		t.Fatal("identity exception defeated custom terms")
	}
}

func TestStructuredAddressesSharePrivacyAndRestorePolicy(t *testing.T) {
	for _, address := range []string{"10.22.33.44", "2001:db8::17", "app.run", "internal_gateway"} {
		config := ruleConfig()
		e := New(config, nil)
		e.HostID = "fixture"
		h := protocol.Host{Address: address, SSHSettings: protocol.SSHSettings{PrivateKeyPath: "/keys/fixture-private", AgentSocket: "/agent/fixture-socket"}}
		e.Config.CustomTerms = []string{"fixture-private", "fixture-socket"}
		projected := e.Host(h)
		job := e.Job(protocol.Job{TargetAddress: address}, h)
		if projected.Address == address || projected.Address != job.TargetAddress || projected.PrivateKeyPath == h.PrivateKeyPath || projected.AgentSocket == h.AgentSocket {
			t.Fatal("metadata channels disagree", projected, job)
		}
		if restored, _, err := e.Map.Restore(projected.Address, "fixture", 4096); err != nil || restored != address {
			t.Fatal("structured address cannot be referenced", address, restored, err)
		}
		e.Config.Network = false
		if got := e.Host(h).Address; got != address {
			t.Fatal("network switch ignored", address, got)
		}
	}
	config := ruleConfig()
	config.AllowTerms = []AllowTerm{{Value: "app.run", Category: "network"}}
	e := New(config, nil)
	if got := e.Host(protocol.Host{Address: "app.run"}).Address; got != "app.run" {
		t.Fatal("explicit address exception ignored", got)
	}
	e.Config.CustomTerms = []string{"app.run"}
	if got := e.Host(protocol.Host{Address: "app.run"}).Address; got == "app.run" {
		t.Fatal("address exception overrode a custom term")
	}
	job := e.Job(protocol.Job{ResolutionNote: "PASSWORD=fixture-resolution-secret"}, protocol.Host{})
	if strings.Contains(job.ResolutionNote, "fixture-resolution-secret") {
		t.Fatal("resolution note bypassed privacy")
	}
}

func TestFilePrivacyRoundTripAndExactPatch(t *testing.T) {
	for _, mode := range []string{"rules", "rules+model"} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run(mode+fmt.Sprintf("/%q", ending), func(t *testing.T) {
				config := ruleConfig()
				config.Mode = mode
				e := New(config, nil)
				e.HostID = "fixture"
				e.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) { return nil, nil })
				raw := strings.Join([]string{"color=\x1b[31mred\x1b[0m", "API_KEY=fixture-api-key-A93", "-----BEGIN PRIVATE KEY-----", "fictional-key-first-A93", "", "fictional-key-last-B94", "-----END PRIVATE KEY-----", "PORT=8080", ""}, ending)
				safe, err := e.FilterFile(t.Context(), raw)
				if err != nil || strings.Contains(safe, "fixture-api-key-A93") || strings.Contains(safe, "fictional-key-") || !strings.HasPrefix(safe, "color=\x1b[31mred\x1b[0m"+ending) {
					t.Fatal("file leaked or non-sensitive bytes changed", safe, err)
				}
				if strings.Count(safe, "\n") != strings.Count(raw, "\n") || strings.Count(safe, "\r") != strings.Count(raw, "\r") {
					t.Fatal("file line structure changed")
				}
				if restored, _, err := e.Map.Restore(safe, "fixture", protocol.MaxTextFileBytes); err != nil || restored != raw {
					t.Fatal("file did not round-trip byte for byte", err)
				}
				lines := strings.Split(strings.TrimSuffix(safe, "\n"), "\n")
				patch := fmt.Sprintf("@@ -1,%d +1,%d @@\n", len(lines), len(lines))
				for _, line := range lines {
					if line == "PORT=8080" || line == "PORT=8080\r" {
						patch += "-" + line + "\n+" + strings.Replace(line, "8080", "9090", 1) + "\n"
					} else {
						patch += " " + line + "\n"
					}
				}
				restored, _, err := e.Map.Restore(patch, "fixture", protocol.MaxTextFileBytes)
				if err != nil {
					t.Fatal("patch aliases cannot be restored", err)
				}
				got, err := filepatch.Apply(raw, restored)
				if err != nil || got != strings.Replace(raw, "PORT=8080", "PORT=9090", 1) {
					t.Fatal("privacy broke exact patch or unrelated bytes changed", err)
				}
				if _, _, err := e.Map.Restore(safe, "other-host", protocol.MaxTextFileBytes); err == nil {
					t.Fatal("per-line file aliases lost host isolation")
				}
			})
		}
	}
}

func TestFilePrivacyFailureDoesNotReleaseOriginal(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	e := New(config, nil)
	if safe, err := e.FilterFile(t.Context(), "PASSWORD=fixture-private\r\n"); err == nil || safe != "" {
		t.Fatal("missing model released file content", safe, err)
	}
	e = New(ruleConfig(), &Mapper{MaxBytes: 1})
	safe, err := e.FilterFile(t.Context(), "-----BEGIN PRIVATE KEY-----\nfictional-body\n-----END PRIVATE KEY-----\n")
	if err != nil || strings.Contains(safe, "fictional-body") || !strings.Contains(safe, AliasCapacity) {
		t.Fatal("capacity exhaustion exposed file", safe, err)
	}
	if _, _, err := e.Map.Restore(safe, "", protocol.MaxTextFileBytes); err == nil {
		t.Fatal("capacity placeholder silently produced a writable file")
	}
}

func TestFileControlProjectionAndKnownMultilinePreserveSourcePermission(t *testing.T) {
	for _, value := range []string{"fictional-first-A93\nfictional-second-B94", "fictional-control-value-A93"} {
		e := New(ruleConfig(), nil)
		alias := e.Map.alias("SECRET", value, "fixture", true)
		e.Map.CommitRestores([]string{alias})
		raw := value
		if !strings.Contains(value, "\n") {
			raw = strings.Replace(value, "control", "con\x1b[31mtrol", 1)
		}
		for _, host := range []string{"other-host", "fixture"} {
			e.HostID = host
			safe, err := e.FilterFile(t.Context(), raw)
			if err != nil || strings.Contains(safe, "fictional-first") || strings.Contains(safe, "fictional-control") {
				t.Fatal("known file value leaked", safe, err)
			}
			restored, _, err := e.Map.Restore(safe, host, protocol.MaxTextFileBytes)
			if host == "fixture" && (err != nil || restored != raw) {
				t.Fatal("derived alias lost authorized source or original bytes", restored, err)
			}
			if host != "fixture" && err == nil {
				t.Fatal("derived alias granted a new source host")
			}
		}
	}
	e := New(ruleConfig(), nil)
	raw := "color=\x1b[32mgreen\x1b[0m\r\npass\x1b[31mword=fixture-hidden-A93\r\nPORT=8080\r\n"
	safe, err := e.FilterFile(t.Context(), raw)
	if err != nil || strings.Contains(safe, "fixture-hidden-A93") || !strings.HasPrefix(safe, "color=\x1b[32mgreen\x1b[0m\r\n") {
		t.Fatal("control projection weakened detection or changed normal escapes", safe, err)
	}
	if restored, _, err := e.Map.Restore(safe, "", 4096); err != nil || restored != raw {
		t.Fatal("control projection lost original bytes", restored, err)
	}
}

func TestFileFragmentsDoNotBecomeGlobalSecretsAfterRestore(t *testing.T) {
	for _, tail := range []string{"==", "k=", "AQ==", "g="} {
		for _, patch := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/patch=%t", tail, patch), func(t *testing.T) {
				e := New(ruleConfig(), nil)
				e.HostID = "fixture"
				raw := "-----BEGIN PRIVATE KEY-----\nfictional-pem-body-A93\n" + tail + "\n-----END PRIVATE KEY-----\nPORT=8080\n"
				var report RedactReport
				safe, err := e.WithReport(&report).FilterFile(t.Context(), raw)
				if err != nil || strings.Contains(safe, "fictional-pem-body") || strings.Contains(safe, tail+"\n") {
					t.Fatal("file fragment was exposed", safe, err)
				}
				e.Map.CommitDetections(report)
				ordinary := "if (a == b) ok=true; AQ== g= k=\n-----BEGIN PRIVATE KEY-----\nDocumentation only\n"
				if got := e.Text("if (a == b) ok=true; AQ== g= k="); got != "if (a == b) ok=true; AQ== g= k=" {
					t.Fatal("file delivery polluted ordinary output", got)
				}
				input := strings.Replace(safe, "PORT=8080", "PORT=9090", 1)
				if patch {
					lines := strings.Split(strings.TrimSuffix(safe, "\n"), "\n")
					input = fmt.Sprintf("@@ -1,%d +1,%d @@\n", len(lines), len(lines))
					for _, line := range lines {
						if line == "PORT=8080" {
							input += "-PORT=8080\n+PORT=9090\n"
						} else {
							input += " " + line + "\n"
						}
					}
				}
				restored, err := e.Map.RestoreWithReport(input, "fixture", 4096, e.Config, false)
				if err != nil {
					t.Fatal(err)
				}
				got := restored.Text
				if patch {
					got, err = filepatch.Apply(raw, restored.Text)
				}
				if err != nil || got != strings.Replace(raw, "PORT=8080", "PORT=9090", 1) {
					t.Fatal("fragment aliases broke file write", got, err)
				}
				e.Map.CommitRestores(restored.Aliases)
				if spans := e.knownSpans(ordinary); len(spans) != 0 {
					t.Fatal("PEM fragments became global matching rules", spans)
				}
				for _, secrets := range []bool{true, false} {
					e.Config.Secrets = secrets
					input := "if (a == b) ok=true; AQ== g= k="
					if got := e.Text(input); got != input {
						t.Fatal("restored fragment damaged subsequent output", got)
					}
				}
				// Independent credential evidence must still protect this same value.
				e.Config.Secrets = true
				credential := e.Text("PASSWORD=" + tail)
				outcome, err := e.Map.RestoreWithReport(credential, "fixture", 4096, e.Config, false)
				if err != nil || outcome.Text != "PASSWORD="+tail {
					t.Fatal("independent credential cannot be restored", outcome, err)
				}
				e.Map.CommitRestores(outcome.Aliases)
				if e.Text("prefix"+tail+"suffix") == "prefix"+tail+"suffix" {
					t.Fatal("fragment exemption weakened an independent credential")
				}
				// Reading the file again must not downgrade existing evidence.
				safe, err = e.FilterFile(t.Context(), raw)
				if err != nil {
					t.Fatal(err)
				}
				e.Map.CommitRestores(aliasPattern.FindAllString(safe, -1))
				if e.Text("prefix"+tail+"suffix") == "prefix"+tail+"suffix" {
					t.Fatal("file fragment downgraded a proven credential")
				}
			})
		}
	}
}

func TestCommonHostUsernameDoesNotOverrideEmailPolicy(t *testing.T) {
	for _, user := range []string{"admin", "user", "root"} {
		config := ruleConfig()
		config.Network = false
		config.HideHostMeta = true
		e := New(config, nil).WithHost(protocol.Host{User: user})
		identity, report := e.TextWithReport("user=" + user)
		e.Map.CommitDetections(report)
		e.Map.CommitRestores(aliasPattern.FindAllString(identity, -1))
		for _, input := range []string{user + "@example.com", "contact=" + user + "@example.com", "user=" + user + "@example.com", user + "@example.com: contact support"} {
			_, report := e.TextWithReport(input)
			if len(report.Hits) != 1 || report.Hits[0].Category != "pii" {
				t.Fatal("host username overrode email classification", input, report)
			}
			e.Config.PII = false
			if got := e.Text(input); got != input {
				t.Fatal("host username bypassed disabled email protection", input, got)
			}
			e.Config.PII = true
		}
		e.Config.AllowTerms = []AllowTerm{{Value: user + "@example.com", Category: "pii"}}
		if got := e.Text(user + "@example.com"); got != user+"@example.com" {
			t.Fatal("host username overrode email exception", got)
		}
		e.Config.PII = false
		for _, input := range []string{"ssh " + user + "@example.com", "scp file " + user + "@example.com:/tmp/file", user + "@example.com:~$", user + "@internal_gateway"} {
			if got := e.Text(input); got == input {
				t.Fatal("SSH identity lost metadata protection", input)
			}
		}
	}
}

func TestFileProjectionPreservesOrdinaryCRLF(t *testing.T) {
	for _, input := range []string{"PORT=8080\r\nREADY=true\r\n", "pass\rword=fixture-A93\r\n", "pass\x1b[31mword=fixture-A93\r\n"} {
		var offsets []int
		state := byte(0)
		plain := stripANSIProjected(input, &state, &offsets)
		if !strings.ContainsAny(input, "\x1b") && !strings.Contains(input, "pass\rword") && plain != input {
			t.Fatal("ordinary CRLF needlessly triggers another rule scan", plain)
		}
		if strings.Contains(input, "pass") && plain != "password=fixture-A93\r\n" {
			t.Fatal("file projection retained obfuscating controls", plain)
		}
		for i := range len(plain) {
			if plain[i] != input[offsets[i]] {
				t.Fatal("file projection lost original byte offsets")
			}
		}
	}
	if StripANSI("a\r\nb") != "a\nb" {
		t.Fatal("file handling changed terminal normalization")
	}
}
