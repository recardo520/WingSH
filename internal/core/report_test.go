package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func TestReportUsesDisplayPrivacyWhenHostOffAndIndependentCache(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	w := recordedTask(t, c, h, []string{"PASSWORD=fictional-", "report-secret\nserver=10.21.32.43\n"})
	p := protocol.ReportParams{JobIDs: []string{w.job.ID}}
	page, err := c.ReportStart(context.Background(), p, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page.Text, "fictional-report-secret") || strings.Contains(page.Text, "10.21.32.43") || strings.Contains(page.Text, "sx-") || !strings.Contains(page.Text, "<REDACTED_") || page.Mode != "rules" {
		t.Fatalf("unsafe report: %+v", page)
	}
	if len(c.outputState.historyRedactions) != 0 {
		t.Fatal("export consumed online cache")
	}
	// GUI exports cannot be fetched through AI IPC, even with the correct ID.
	gui, err := c.ReportStart(context.Background(), p, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.ReportRead(context.Background(), protocol.ReportParams{ID: gui.ID}, false); err == nil {
		t.Fatal("GUI report crossed AI boundary")
	}
	config := store.DefaultPrivacy()
	config.Mode = "rules"
	config.CustomTerms = []string{"server"}
	if _, err = c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	if _, err = c.ReportRead(context.Background(), protocol.ReportParams{ID: page.ID}, false); err == nil || asError(err).Code != "REDACTION_CONFIG_CHANGED" {
		t.Fatal("stale report exposed", err)
	}
}

func TestReportPagesBelowIPCResponseLimitAndRevocation(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	texts := make([]string, 1900)
	for i := range texts {
		texts[i] = strings.Repeat("normal output ", 100) + "\n"
	}
	w := recordedTask(t, c, h, texts)
	page, err := c.ReportStart(context.Background(), protocol.ReportParams{JobIDs: []string{w.job.ID}}, false)
	if err != nil {
		t.Fatal(err)
	}
	count, total := 0, 0
	for {
		b, _ := json.Marshal(page)
		if len(b) > 1<<20 {
			t.Fatal("oversized IPC page", len(b))
		}
		count++
		total += len(page.Text)
		if !page.HasMore {
			break
		}
		page, err = c.ReportRead(context.Background(), protocol.ReportParams{ID: page.ID, After: page.NextAfter}, false)
		if err != nil {
			t.Fatal(err)
		}
	}
	if total < 2<<20 || count < 2 {
		t.Fatal("did not exercise multi-response export", count, total)
	}
	if _, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "deny"}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.ReportRead(context.Background(), protocol.ReportParams{ID: page.ID}, false); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("revocation bypass", err)
	}
}

func TestReportModelFailureAndWorkspace(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	w := recordedTask(t, c, h, []string{"PASSWORD=not-for-export\n"})
	ws, err := c.SaveWorkspace(WorkspaceInput{Name: "other", HostIDs: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.ReportStart(context.Background(), protocol.ReportParams{JobIDs: []string{w.job.ID}, WorkspaceID: ws.ID}, false); err == nil {
		t.Fatal("workspace bypass")
	}
	config := store.DefaultPrivacy()
	config.Mode = "rules+model"
	if _, err = c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	if p, err := c.ReportStart(context.Background(), protocol.ReportParams{JobIDs: []string{w.job.ID}}, false); err == nil || p.Text != "" {
		t.Fatal("model failure did not fail closed", p, err)
	}
}

func TestReportModelDrainsLastBatchAndHidesHostMetadata(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	c.privacyState.privacyModel.Close()
	c.privacyState.privacyModel = &countedPrivacyModel{}
	config := store.DefaultPrivacy()
	config.Mode = "rules+model"
	config.HideHostMeta = true
	if _, e := c.SaveAppPrivacy(config); e != nil {
		t.Fatal(e)
	}
	texts := make([]string, 380)
	for i := range texts {
		texts[i] = strings.Repeat("normal line ", 90) + "\n"
	}
	texts[len(texts)-1] = "MODEL_FINAL_SENTINEL\nuser=" + h.User + "\naddress=" + h.Address + "\n"
	worker := recordedTask(t, c, h, texts)
	page, e := c.ReportStart(t.Context(), protocol.ReportParams{JobIDs: []string{worker.job.ID}}, false)
	if e != nil {
		t.Fatal(e)
	}
	text := page.Text
	for page.HasMore {
		page, e = c.ReportRead(t.Context(), protocol.ReportParams{ID: page.ID, After: page.NextAfter}, false)
		if e != nil {
			t.Fatal(e)
		}
		text += page.Text
	}
	if !strings.Contains(text, "MODEL_FINAL_SENTINEL") || strings.Contains(text, "user="+h.User) || strings.Contains(text, "address="+h.Address) || strings.Contains(text, "分片尚未") {
		t.Fatal("tail omitted or metadata exposed", text[len(text)-min(len(text), 1000):])
	}
}
