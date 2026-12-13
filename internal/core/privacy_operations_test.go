package core

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

// Use the real SSH/SFTP loopback fixture, RPC admission, encrypted backups,
// approval and remote hash checks. All files and identities belong to this test.
func TestPrivacyAIConfigEditApprovalRollbackLoopback(t *testing.T) {
	for _, method := range []string{"text", "patch"} {
		for _, ending := range []string{"\n", "\r\n"} {
			t.Run(method+"/"+map[string]string{"\n": "LF", "\r\n": "CRLF"}[ending], func(t *testing.T) {
				h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
				h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
				dir, err := filepath.EvalSymlinks(h.remoteHome)
				if err != nil {
					t.Fatal(err)
				}
				name := filepath.Join(dir, "app.env")
				original := strings.Join([]string{"PORT=8080", "DB_PASSWORD=\"Fixture Operations Phrase 121\"", "DATABASE_HOST=db.operations.internal", "LOG_LEVEL=info", ""}, ending)
				if err := os.WriteFile(name, []byte(original), 0600); err != nil {
					t.Fatal(err)
				}
				// Capability failures must be reported, never replaced by a fake metadata
				// probe. Native macOS directories may carry inherited ACL/xattr metadata.
				if _, _, err := h.remote.ReadEditableFile(t.Context(), name); err != nil {
					if runtime.GOOS == "darwin" && asError(err).Code == "CAPABILITY_UNSUPPORTED" {
						t.Skip("native filesystem metadata cannot be preserved; lifecycle requires supported metadata")
					}
					t.Fatal(err)
				}
				cfg := store.DefaultPrivacy()
				cfg.Mode = "rules"
				cfg.Network, cfg.PII = true, true
				cfg.HideHostMeta = false
				if _, err := h.core.SaveAppPrivacy(cfg); err != nil {
					t.Fatal(err)
				}
				response := rpcPrivacy(h.core, "file.read", protocol.FileParams{ConnectionID: h.connID, Path: name})
				if !response.OK {
					t.Fatal(response.Error)
				}
				page := response.Data.(protocol.FilePage)
				if !page.Redacted || strings.Contains(page.Text, "Fixture Operations") || strings.Contains(page.Text, "db.operations.internal") || !strings.Contains(page.Text, "PORT=8080") {
					t.Fatal("AI read leaked or lost editable fields", page)
				}
				if restored, _, err := h.core.privacyState.privacyMapper.Restore(page.Text, h.host.ID, protocol.MaxTextFileBytes); err != nil || restored != original {
					t.Fatal("read lost original bytes", err)
				}
				params := protocol.FileParams{ConnectionID: h.connID, Path: page.Path, ExpectedSHA256: page.SHA256, IdempotencyKey: "ops-edit"}
				expected := strings.Replace(original, "PORT=8080", "PORT=9090", 1)
				if method == "text" {
					params.Text = strings.Replace(page.Text, "PORT=8080", "PORT=9090", 1)
				} else {
					lines := strings.Split(strings.TrimSuffix(page.Text, "\n"), "\n")
					params.Patch = "@@ -1,4 +1,4 @@\n"
					for _, line := range lines {
						if strings.HasPrefix(line, "PORT=8080") {
							params.Patch += "-" + line + "\n+" + strings.Replace(line, "8080", "9090", 1) + "\n"
						} else {
							params.Patch += " " + line + "\n"
						}
					}
				}
				response = rpcPrivacy(h.core, "file.change.create", params)
				if !response.OK {
					t.Fatal(response.Error)
				}
				job := response.Data.(protocol.Job)
				if job.State != "pending_approval" || job.FileApply == nil {
					t.Fatal("write bypassed approval", job)
				}
				if got, err := os.ReadFile(name); err != nil || string(got) != original {
					t.Fatal("remote changed before approval", err)
				}
				details, err := h.core.Details(job.ID)
				if err != nil || details.FileBefore != original || details.FileAfter != expected {
					t.Fatal("approval lost exact candidate", err)
				}
				backup, err := h.core.db.FileRecord(job.FileApply.ChangeID)
				if err != nil || string(backup.Before) != original || string(backup.Candidate) != expected {
					t.Fatal("backup/candidate mismatch", err)
				}
				// A wrong digest cannot approve the pending candidate or modify the file.
				if _, err := h.core.Approve(job.ID, strings.Repeat("0", 64), true); err == nil {
					t.Fatal("wrong digest approved")
				}
				if done := approveFile(t, h.core, job); done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
					t.Fatal("approved change not applied", done)
				}
				if got, err := os.ReadFile(name); err != nil || string(got) != expected {
					t.Fatal("write changed secret or unrelated bytes", err)
				}
				if info, err := os.Stat(name); err != nil || info.Mode().Perm() != 0600 {
					t.Fatal("permissions changed", err)
				}
				again := rpcPrivacy(h.core, "file.change.create", params)
				if !again.OK || again.Data.(protocol.Job).ID != job.ID || !again.Data.(protocol.Job).Reused {
					t.Fatal("retry submitted duplicate", again.Error)
				}
				reread := rpcPrivacy(h.core, "file.read", protocol.FileParams{ConnectionID: h.connID, Path: name})
				if !reread.OK {
					t.Fatal(reread.Error)
				}
				safe := reread.Data.(protocol.FilePage).Text
				if strings.Contains(safe, "Fixture Operations") || !strings.Contains(safe, "PORT=9090") {
					t.Fatal("read-after-write leaked or lost edit", safe)
				}
				response = rpcPrivacy(h.core, "file.rollback", protocol.FileParams{ConnectionID: h.connID, ID: job.FileApply.ChangeID, IdempotencyKey: "ops-rollback"})
				if !response.OK {
					t.Fatal(response.Error)
				}
				rollback := response.Data.(protocol.Job)
				if rollback.State != "pending_approval" {
					t.Fatal("rollback bypassed approval")
				}
				if done := approveFile(t, h.core, rollback); done.State != "succeeded" {
					t.Fatal("rollback failed", done)
				}
				if got, err := os.ReadFile(name); err != nil || string(got) != original {
					t.Fatal("rollback did not restore exact bytes", err)
				}
				// Also exercise a concurrent edit after approval was requested. Approval must
				// terminate with FILE_CONFLICT and preserve the independently changed bytes.
				response = rpcPrivacy(h.core, "file.change.create", protocol.FileParams{ConnectionID: h.connID, Path: name, Text: strings.Replace(page.Text, "PORT=8080", "PORT=9191", 1), ExpectedSHA256: fileHash([]byte(original)), IdempotencyKey: "ops-conflict"})
				if !response.OK {
					t.Fatal(response.Error)
				}
				conflict := response.Data.(protocol.Job)
				other := strings.Replace(original, "PORT=8080", "PORT=7070", 1)
				if err := os.WriteFile(name, []byte(other), 0600); err != nil {
					t.Fatal(err)
				}
				if done := approveFile(t, h.core, conflict); done.State != "failed" || done.Error == nil || done.Error.Code != "FILE_CONFLICT" {
					t.Fatal("concurrent change was overwritten", done)
				}
				if got, err := os.ReadFile(name); err != nil || string(got) != other {
					t.Fatal("conflict changed remote content", err)
				}
			})
		}
	}
}

func TestPrivacyAIFileReadRejectsUnsupportedContent(t *testing.T) {
	h := startSFTPLoopback(t, "confirm", 2)
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.DefaultPrivacy()
	cfg.Mode = "rules"
	cfg.Network, cfg.PII = true, true
	if _, err := h.core.SaveAppPrivacy(cfg); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		data   []byte
		binary bool
		code   string
	}{
		{"invalid-utf8", []byte{0xff, 0xfe, 'P', 'A', 'S', 'S'}, false, "INVALID_ARGUMENT"},
		{"embedded-nul", []byte("PASSWORD=FixtureUnsupported123\x00tail"), false, "INVALID_ARGUMENT"},
		{"oversized", bytes.Repeat([]byte("A"), protocol.MaxTextFileBytes+1), false, "QUOTA_EXCEEDED"},
		{"binary-bypass", []byte("PASSWORD=FixtureUnsupported124"), true, "PERMISSION_DENIED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := filepath.Join(dir, tc.name)
			if err := os.WriteFile(name, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			response := rpcPrivacy(h.core, "file.read", protocol.FileParams{ConnectionID: h.connID, Path: name, Binary: tc.binary})
			if response.OK || response.Error == nil || response.Error.Code != tc.code || response.Data != nil {
				t.Fatal("unsupported content returned", response)
			}
		})
	}
}

func TestPrivacyHistoryPolicyAndProcessRestart(t *testing.T) {
	cipher, err := credential.Cipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db, err := store.Open(dir, cipher)
	if err != nil {
		t.Fatal(err)
	}
	var c *Core
	defer func() {
		if c != nil {
			c.Close()
		}
		if db != nil {
			db.Close()
		}
	}()
	c, err = New(db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	host, err := c.SaveHost(HostInput{Name: "ops-history", Address: "prod.ops.example.com", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.DefaultPrivacy()
	cfg.Mode = "rules"
	cfg.Network, cfg.PII = true, true
	cfg.CustomTerms = []string{"tenant-fixture-125"}
	if _, err := c.SaveAppPrivacy(cfg); err != nil {
		t.Fatal(err)
	}
	original := "PASSWORD=FixtureRestartSecret125\ntenant-fixture-125 user@fixture.example.com prod.ops.example.com\nstatus:200\n"
	worker := recordedTask(t, c, host, []string{original})
	read := func() string {
		t.Helper()
		r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: worker.job.ID})
		if !r.OK {
			t.Fatal(r.Error)
		}
		return outputText(r.Data.(protocol.OutputPage))
	}
	first := read()
	if strings.Contains(first, "FixtureRestartSecret125") || strings.Contains(first, "tenant-fixture-125") || strings.Contains(first, "prod.ops.example.com") {
		t.Fatal("initial history leaked", first)
	}
	aliases := lifecycleAlias.FindAllString(first, -1)
	if len(aliases) < 3 {
		t.Fatal("missing fixture aliases")
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	c = nil
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = nil
	db, err = store.Open(dir, cipher)
	if err != nil {
		t.Fatal(err)
	}
	c, err = New(db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Reverse mappings are session state. Old aliases must be rejected; disk
	// history and persisted privacy policy must produce fresh usable aliases.
	for _, old := range aliases {
		if _, _, err := c.privacyState.privacyMapper.Restore(old, host.ID, 4096); err == nil {
			t.Fatal("restart retained old reverse mapping")
		}
	}
	after := read()
	if strings.Contains(after, "FixtureRestartSecret125") || strings.Contains(after, "tenant-fixture-125") || strings.Contains(after, "prod.ops.example.com") {
		t.Fatal("restart leaked history", after)
	}
	if restored, _, err := c.privacyState.privacyMapper.Restore(after, host.ID, 4096); err != nil || restored != original {
		t.Fatal("new history aliases unusable", err)
	}
	// Apply several policy revisions to the same persisted history cache.
	cfg.PII = false
	cfg.AllowTerms = []redact.AllowTerm{{Value: host.Address, Category: "network"}}
	cfg.CustomTerms = []string{"status:200"}
	if _, err := c.SaveAppPrivacy(cfg); err != nil {
		t.Fatal(err)
	}
	// Removing a custom term does not revoke delivered detection evidence.
	// Explicitly reset mappings as well to test a clean current-policy rebuild.
	if err := c.replaceMappingsForTest(); err != nil {
		t.Fatal(err)
	}
	changed := read()
	for _, visible := range []string{"tenant-fixture-125", "user@fixture.example.com", host.Address} {
		if !strings.Contains(changed, visible) {
			t.Fatal("history ignored current exception", changed)
		}
	}
	if strings.Contains(changed, "status:200") || strings.Contains(changed, "FixtureRestartSecret125") {
		t.Fatal("history ignored new sensitive policy", changed)
	}
	cfg.AllowTerms = nil
	cfg.PII = true
	cfg.CustomTerms = []string{"tenant-fixture-125"}
	if _, err := c.SaveAppPrivacy(cfg); err != nil {
		t.Fatal(err)
	}
	protected := read()
	if strings.Contains(protected, "tenant-fixture-125") || strings.Contains(protected, "user@fixture.example.com") || strings.Contains(protected, host.Address) {
		t.Fatal("re-enabled policy reused unprotected cache", protected)
	}
	// A deleted host's retained encrypted history remains desktop-only.
	if err := c.DeleteHost(host.ID); err != nil {
		t.Fatal(err)
	}
	if r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: worker.job.ID}); r.OK || r.Error == nil || r.Error.Code != "PERMISSION_DENIED" {
		t.Fatal("deleted host history exposed to AI")
	}
	gui, err := c.Output(protocol.ListParams{ID: worker.job.ID, Raw: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	var raw strings.Builder
	for _, event := range gui.Events {
		raw.WriteString(event.Text)
	}
	if raw.String() != original {
		t.Fatal("desktop lost original historical evidence")
	}
}

func TestPrivacyAICommandApprovalEnvAndSecretEchoLoopback(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "deploy-check", true: "failed-auth-diagnostic"}[failure], func(t *testing.T) {
			h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
			h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
			dir, err := filepath.EvalSymlinks(h.remoteHome)
			if err != nil {
				t.Fatal(err)
			}
			// This literal would execute command substitution if restored into a script.
			// It is sent as environment data and must remain literal throughout exec.
			secret := "fixture phrase $(touch wingsh-fixture-injected) 126"
			cfg := store.DefaultPrivacy()
			cfg.Mode = "rules"
			if _, err := h.core.SaveAppPrivacy(cfg); err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, "command.env")
			if err := os.WriteFile(name, []byte("DB_PASSWORD=\""+secret+"\"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			read := rpcPrivacy(h.core, "file.read", protocol.FileParams{ConnectionID: h.connID, Path: name})
			if !read.OK {
				t.Fatal(read.Error)
			}
			tokens := lifecycleAlias.FindAllString(read.Data.(protocol.FilePage).Text, -1)
			if len(tokens) != 1 {
				t.Fatal("file read did not return one credential alias")
			}
			e := h.core.snapshotPrivacy(h.host.ID).engine
			alias := tokens[0]
			script := "printf 'status:200 port:8080\n'; printf '%s\n' \"$DB_PASSWORD\"; printf '%s\n' \"$DB_PASSWORD\" >&2\n"
			if failure {
				script += "printf 'ERROR authentication rejected code:401\n' >&2; exit 7\n"
			} else {
				script += "printf 'deployment check complete\n'\n"
			}
			p := protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "ops-env", Script: script, Cwd: dir, Env: map[string]string{"DB_PASSWORD": alias}}
			r := rpcPrivacy(h.core, "jobs.start", p)
			if !r.OK {
				t.Fatal(r.Error)
			}
			job := r.Data.(protocol.Job)
			if job.State != "pending_approval" {
				t.Fatal("command bypassed approval", job)
			}
			detail, err := h.core.Details(job.ID)
			if err != nil || detail.Script != script || !slices.Contains(detail.Execution.Env, "DB_PASSWORD="+secret) {
				t.Fatal("approval lost literal data", err)
			}
			done := approveFile(t, h.core, job)
			want := "succeeded"
			if failure {
				want = "failed"
			}
			if done.State != want {
				t.Fatal("wrong execution outcome", done)
			}
			r = rpcPrivacy(h.core, "jobs.output", protocol.ListParams{ID: job.ID})
			if !r.OK {
				t.Fatal(r.Error)
			}
			page := r.Data.(protocol.OutputPage)
			out := outputText(page)
			if !page.Redacted || strings.Contains(out, "fixture phrase") || strings.Contains(out, "wingsh-fixture-injected") || !strings.Contains(out, "status:200 port:8080") {
				t.Fatal("AI command output leaked or lost status", out)
			}
			restored, _, err := e.Map.Restore(out, h.host.ID, 8192)
			if err != nil || strings.Count(restored, secret) != 2 || strings.Count(restored, "\n") != 4 {
				t.Fatal("stdout/stderr echo not reversibly protected", err)
			}
			if failure && !strings.Contains(out, "ERROR authentication rejected code:401") {
				t.Fatal("failure diagnosis lost", out)
			}
			if _, err := os.Stat(filepath.Join(dir, "wingsh-fixture-injected")); !os.IsNotExist(err) {
				t.Fatal("environment literal evaluated", err)
			}
		})
	}
}
