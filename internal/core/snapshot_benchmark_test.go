package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

// Exercise the real read transaction and wire encoding, excluding fixture setup.
func BenchmarkDesktopRefresh(b *testing.B) {
	key, err := credential.Cipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		b.Fatal(err)
	}
	db, err := store.Open(b.TempDir(), key)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	for n := range 500 {
		id := fmt.Sprintf("host-%03d", n)
		if err := db.SaveHost(protocol.Host{ID: id, Name: id, Address: "example.invalid", Port: 22, User: "fixture"}); err != nil {
			b.Fatal(err)
		}
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for n := range 10000 {
		id := fmt.Sprintf("job-%05d", n)
		j := protocol.Job{ID: id, IdempotencyKey: id, HostID: fmt.Sprintf("host-%03d", n%500), CreatedAt: start.Add(time.Duration(n) * time.Second), State: "succeeded"}
		if _, _, err := db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
			b.Fatal(err)
		}
	}
	c, err := New(db, nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer c.Close()
	for _, test := range []struct {
		name        string
		domains     SnapshotDomains
		hosts, jobs int
	}{
		{"full", SnapshotDomains{}, 500, 200},
		{"jobs", SnapshotDomains{Jobs: true}, 0, 200},
		{"connections", SnapshotDomains{Connections: true}, 0, 0},
	} {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			var size int
			for b.Loop() {
				var s Snapshot
				var err error
				if test.name == "full" {
					s, err = c.Snapshot()
				} else {
					s, err = c.SnapshotDomains(test.domains)
				}
				if err != nil || len(s.Hosts) != test.hosts || len(s.Jobs) != test.jobs {
					b.Fatal(err, len(s.Hosts), len(s.Jobs))
				}
				data, err := json.Marshal(s)
				if err != nil {
					b.Fatal(err)
				}
				size = len(data)
			}
			b.ReportMetric(float64(size), "wire-B/op")
		})
	}
	b.Run("progress", func(b *testing.B) {
		b.ReportAllocs()
		var size int
		evidence := protocol.FileEvidence{ChangeID: "fixture-change", State: "not_applied", Phase: "uploading", Transferred: 1 << 20, Total: 1 << 30, SpeedBPS: 1 << 19}
		for b.Loop() {
			c.mu.Lock()
			c.signalProgress("job-09999", evidence)
			c.mu.Unlock()
			data, err := json.Marshal(c.TakeDesktopChanges())
			if err != nil {
				b.Fatal(err)
			}
			size = len(data)
		}
		b.ReportMetric(float64(size), "wire-B/op")
	})
}
