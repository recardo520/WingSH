package core

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
	vtmodel "wingsh/internal/terminal"
)

// These exercise the actual AI RPC dispatcher and encrypted local history,
// without an SSH service or changes to configured user hosts.
func TestPrivacyOperationsCorpusAcrossAIRPCAndHistory(t *testing.T) {
	fixtures := []struct {
		name, text, secret, preserve string
	}{
		{"cli", "mysql -pFixtureRPCCli81 --port=3306\n", "FixtureRPCCli81", "mysql -p"},
		{"php", "$config['db_password'] = 'FixtureRPCPhp82';\n", "FixtureRPCPhp82", "['db_password'] = '"},
		{"webhook", "https://open.feishu.cn/open-apis/bot/v2/hook/FixtureRPCHook83\n", "FixtureRPCHook83", "/open-apis/bot/v2/hook/"},
		{"chinese", "密码：FixtureRPCZh84，重试\n", "FixtureRPCZh84", "，重试"},
		{"env-json", "{\"Env\":[\"DB_PASSWORD=FixtureRPCEnv85\",\"TZ=Asia/Shanghai\"]}\n", "FixtureRPCEnv85", "\",\"TZ=Asia/Shanghai\"]}"},
		{"query", "https://github.com/app?%74oken=FixtureRPCQuery86&sslmode=require\n", "FixtureRPCQuery86", "&sslmode=require"},
		{"stack", "Caused by: com.example.OrderService.local(OrderService.java:81)\nTOKEN=FixtureRPCStack87\n", "FixtureRPCStack87", "com.example.OrderService.local(OrderService.java:81)"},
		{"passphrase", "DB_PASSWORD=\"Fixture RPC phrase 88\"\n", "Fixture RPC phrase 88", "DB_PASSWORD=\""},
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			c := securityCore(t)
			h := managedHost(t, c)
			p := store.DefaultPrivacy()
			p.Mode, p.HideHostMeta = "rules", false
			if _, err := c.SaveAppPrivacy(p); err != nil {
				t.Fatal(err)
			}
			cut := strings.Index(fixture.text, fixture.secret) + len(fixture.secret)/2
			worker := privateTask(t, c, h)
			worker.outputLog = c.db.BeginOutput(worker.job)
			for _, text := range []string{fixture.text[:cut], fixture.text[cut:]} {
				c.appendOutput(worker, "stdout", []byte(text))
			}
			state := c.snapshotPrivacy(h.ID)
			var liveOutput string
			for _, source := range []string{"live", "history"} {
				if source == "history" {
					c.mu.Lock()
					worker.job.State = "succeeded"
					err := c.save(worker, "fixture finished", nil)
					c.mu.Unlock()
					if err != nil {
						t.Fatal(err)
					}
					if err := c.db.FlushOutput(); err != nil {
						t.Fatal(err)
					}
					c.mu.Lock()
					c.expire(time.Now().Add(11 * time.Minute))
					_, retained := c.jobState.tasks[worker.job.ID]
					c.mu.Unlock()
					if retained {
						t.Fatal("fixture did not leave memory")
					}
				}
				response := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: worker.job.ID})
				if !response.OK {
					t.Fatal(response.Error)
				}
				page := response.Data.(protocol.OutputPage)
				safe := outputText(page)
				if !page.Redacted || strings.Contains(safe, fixture.secret) || !strings.Contains(safe, fixture.preserve) {
					t.Fatal("AI output leaked or lost operational syntax", source, safe)
				}
				if original, _, err := state.engine.Map.Restore(safe, h.ID, 4096); err != nil || original != fixture.text {
					t.Fatal("AI output failed round trip", err)
				}
				if source == "live" {
					liveOutput = safe
				} else if safe != liveOutput {
					t.Fatal("history changed aliases")
				}
				if raw := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: worker.job.ID, Raw: true}); raw.OK || raw.Error.Code != "PERMISSION_DENIED" {
					t.Fatal("AI raw bypass accepted")
				}
				gui, err := c.Output(protocol.ListParams{ID: worker.job.ID, Raw: true}, true)
				var original strings.Builder
				for _, event := range gui.Events {
					original.WriteString(event.Text)
				}
				if err != nil || original.String() != fixture.text {
					t.Fatal("desktop original changed", err)
				}
			}
			// The terminal uses the real VT model and the public AI RPC path.
			model, err := vtmodel.New(160, 10)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(model.Close)
			if err := model.Append([]byte(strings.ReplaceAll(fixture.text, "\n", "\r\n"))); err != nil {
				t.Fatal(err)
			}
			terminal := &liveTerminal{view: protocol.TerminalView{ID: fmt.Sprintf("corpus-%s", fixture.name), HostID: h.ID, State: "ready", InputOwner: "ai", ReadAllowed: true}, model: model, cancel: func() {}}
			c.mu.Lock()
			if c.terminalState.terminals == nil {
				c.terminalState.terminals = map[string]*liveTerminal{}
			}
			c.terminalState.terminals[terminal.view.ID] = terminal
			c.mu.Unlock()
			response := rpcPrivacy(c, "terminals.read", protocol.TerminalParams{ID: terminal.view.ID})
			if !response.OK {
				t.Fatal(response.Error)
			}
			read := response.Data.(protocol.TerminalRead)
			text := strings.Join(read.Screen.Lines, "\n")
			if !read.Redacted || strings.Contains(text, fixture.secret) || !strings.Contains(text, fixture.preserve) || read.Screen.ANSI != "" {
				t.Fatal("AI terminal leaked or lost syntax", text)
			}
			gui, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: terminal.view.ID}, true)
			if err != nil || !strings.Contains(strings.Join(gui.Screen.Lines, "\n"), fixture.secret) {
				t.Fatal("desktop terminal changed", err)
			}
		})
	}
}
