package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
	"wingsh/internal/core"
	"wingsh/internal/credential"
	"wingsh/internal/store"
)

// Exercise Wails' real reflection registration and JSON argument conversion.
// Browser fixtures cannot detect a moved/renamed Go service binding.
func TestWailsServiceBindingRoundTrip(t *testing.T) {
	aead, err := credential.Cipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir(), aead)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c, err := core.New(db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = application.New(application.Options{})
	bindings := application.NewBindings(nil, nil)
	service := New(c)
	if err := bindings.Add(application.NewService(service)); err != nil {
		t.Fatal(err)
	}
	if bindings.Get(&application.CallOptions{MethodName: "wingsh/internal/desktop.Service.HandleWindowFilesDropped"}) != nil {
		t.Fatal("native file drop callback must not be exposed as a webview operation")
	}
	for _, method := range desktopMethods() {
		if bindings.Get(&application.CallOptions{MethodName: "wingsh/internal/desktop.Service." + method.Name}) == nil {
			t.Errorf("missing Wails binding: %s", method.Name)
		}
	}
	for _, sample := range []struct {
		name  string
		args  []json.RawMessage
		field string
	}{
		{"Snapshot", nil, "hosts"},
		{"SnapshotDomains", []json.RawMessage{json.RawMessage(`{"jobs":true}`)}, "jobs"},
		{"AppPrivacy", nil, "mode"},
		{"SaveAppPrivacy", []json.RawMessage{json.RawMessage(`{"mode":"rules","redact_secrets":true,"scope":"all","custom_terms":[]}`)}, "scope"},
		{"Terminals", []json.RawMessage{json.RawMessage(`{}`)}, "items"},
		{"FileBackupUsage", nil, ""},
		{"FileBackups", []json.RawMessage{json.RawMessage(`{"limit":50,"offset":0}`)}, "items"},
		{"FileBackupIDs", []json.RawMessage{json.RawMessage(`{"search":"no-match"}`)}, ""},
		{"SFTPTransfers", []json.RawMessage{json.RawMessage(`""`)}, "items"},
	} {
		t.Run(sample.name, func(t *testing.T) {
			method := bindings.Get(&application.CallOptions{MethodName: "wingsh/internal/desktop.Service." + sample.name})
			if method == nil {
				t.Fatal("stable Wails binding was not registered")
			}
			result, err := method.Call(t.Context(), sample.args)
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if sample.field != "" && !bytes.Contains(data, []byte(`"`+sample.field+`"`)) {
				t.Fatalf("unexpected response shape: %s", data)
			}
		})
	}
	// A partial snapshot must not clear an existing pending-approval badge.
	service.lastPending = 3
	badges := []int{}
	SetWindowCallbacks(service, nil, func(n int) { badges = append(badges, n) })
	scoped, err := service.SnapshotDomains(core.SnapshotDomains{Connections: true})
	if err != nil || scoped.Snapshot.Connections == nil || scoped.Snapshot.Jobs != nil || len(badges) != 0 || service.lastPending != 3 {
		t.Fatal("connection read reset unrelated state", err, badges)
	}
	if _, err := service.SnapshotDomains(core.SnapshotDomains{Jobs: true}); err != nil || len(badges) != 1 || badges[0] != 0 || service.lastPending != 0 {
		t.Fatal("jobs read did not refresh badge", err, badges)
	}
	pulse := bindings.Get(&application.CallOptions{MethodName: "wingsh/internal/desktop.Service.Pulse"})
	if pulse == nil {
		t.Fatal("Pulse binding missing")
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := pulse.Call(cancelled, []json.RawMessage{json.RawMessage(`{}`)}); err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) {
		t.Fatal("Pulse did not receive the Wails invocation cancellation", err)
	}
	preview := bindings.Get(&application.CallOptions{MethodName: "wingsh/internal/desktop.Service.PreviewPrivacy"})
	if preview == nil {
		t.Fatal("privacy preview binding missing")
	}
	safe, err := preview.Call(t.Context(), []json.RawMessage{
		json.RawMessage(`{"mode":"rules","redact_secrets":true}`),
		json.RawMessage(`"PASSWORD=fixture-binding-pass"`),
	})
	if err != nil || strings.Contains(safe.(string), "fixture-binding-pass") {
		t.Fatal("privacy configuration alias lost Wails JSON conversion", safe, err)
	}
	method := bindings.Get(&application.CallOptions{MethodName: "wingsh/internal/desktop.Service.SFTPList"})
	if method == nil {
		t.Fatal("SFTPList binding missing")
	}
	_, err = method.Call(t.Context(), []json.RawMessage{json.RawMessage(`{"connection_id":"missing","path":"/"}`)})
	if err == nil || !strings.Contains(err.Error(), "SFTP 操作需要已就绪的 SSH 连接") {
		t.Fatalf("binding lost backend failure: %v", err)
	}
}
