package sshconn

import (
	"context"
	"testing"
	"time"
)

func TestPulseChannelAdmissionSkipsWithoutLeakingQuota(t *testing.T) {
	c := &Connection{Platform: "darwin/arm64", done: make(chan struct{}), pool: &channelPool{budget: 2}}
	release, err := c.pool.acquire(context.Background(), c.done)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err = c.InspectPulseReadOnly(ctx); err == nil {
		t.Fatal("pulse bypassed busy channel pool")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatal("pulse entered long task queue", elapsed)
	}
	c.pool.mu.Lock()
	defer c.pool.mu.Unlock()
	if c.pool.ordinary != 1 || len(c.pool.waiting) != 0 {
		t.Fatal("pulse quota leaked")
	}
}

func TestParseLinuxPulseOutput(t *testing.T) {
	now := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)

	// Standard Linux output with MemAvailable and spaces in filesystem column.
	raw := `---STAT1---
cpu  1000 0 200 8800 0 0 0 0 0 0
---STAT2---
cpu  1020 0 205 8875 0 0 0 0 0 0
---MEM---
MemTotal:       16384000 kB
MemFree:         2000000 kB
MemAvailable:    8192000 kB
Buffers:          500000 kB
Cached:          4000000 kB
---DISK---
/dev/mapper/my vg-root 104857600 31457280 73400320 30% /
`
	res, err := parseLinuxPulseOutput(raw, now)
	if err != nil {
		t.Fatalf("parseLinuxPulseOutput failed: %v", err)
	}
	if res.Kind != "pulse" || res.State != "ok" {
		t.Fatalf("unexpected result header: %+v", res)
	}
	data := res.Data.(map[string]any)
	cpu := data["cpu"].(map[string]any)
	// delta total = 100, delta idle = 75 -> 25% busy
	if pct := cpu["usage_percent"].(float64); pct < 24.9 || pct > 25.1 {
		t.Fatalf("expected ~25%% cpu, got %v", pct)
	}
	mem := data["memory"].(map[string]any)
	if mem["total_bytes"].(uint64) != 16384000*1024 || mem["available_bytes"].(uint64) != 8192000*1024 {
		t.Fatalf("unexpected memory: %+v", mem)
	}
	disk := data["disk"].(map[string]any)
	if disk["mount"] != "/" || disk["total_bytes"].(uint64) != 104857600*1024 || disk["available_bytes"].(uint64) != 73400320*1024 {
		t.Fatalf("unexpected disk: %+v", disk)
	}

	// Legacy Linux without MemAvailable + zero-delta idle CPU.
	legacy := `---STAT1---
cpu  500 0 100 9400 0 0 0 0
---STAT2---
cpu  500 0 100 9400 0 0 0 0
---MEM---
MemTotal:        4096000 kB
MemFree:         1000000 kB
Buffers:          200000 kB
Cached:           800000 kB
---DISK---
/dev/vda1 52428800 10485760 41943040 20% /
`
	res2, err := parseLinuxPulseOutput(legacy, now)
	if err != nil {
		t.Fatalf("legacy parse failed: %v", err)
	}
	data2 := res2.Data.(map[string]any)
	if pct := data2["cpu"].(map[string]any)["usage_percent"].(float64); pct != 0 {
		t.Fatalf("expected 0%% for zero-delta idle, got %v", pct)
	}
	if avail := data2["memory"].(map[string]any)["available_bytes"].(uint64); avail != 2000000*1024 {
		t.Fatalf("expected MemFree+Buffers+Cached fallback, got %d", avail)
	}
}

func TestParseDarwinPulseOutput(t *testing.T) {
	now := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
	raw := `---CPU---
CPU usage: 12.50% user, 5.50% sys, 82.00% idle
---MEMTOTAL---
17179869184
---VMSTAT---
Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                               100000.
Pages inactive:                           200000.
---DISK---
/dev/disk3s1s1 482797652 10845672 200123456 6% /
`
	res, err := parseDarwinPulseOutput(raw, now)
	if err != nil {
		t.Fatalf("parseDarwinPulseOutput failed: %v", err)
	}
	data := res.Data.(map[string]any)
	if data["cpu"].(map[string]any)["summary"] != "CPU usage: 12.50% user, 5.50% sys, 82.00% idle" {
		t.Fatalf("unexpected darwin cpu: %+v", data["cpu"])
	}
	mem := data["memory"].(map[string]any)
	if mem["total_bytes"].(uint64) != 17179869184 || mem["page_statistics"] == "" {
		t.Fatalf("unexpected darwin memory: %+v", mem)
	}
	disk := data["disk"].(map[string]any)
	if disk["mount"] != "/" || disk["total_bytes"].(uint64) != 482797652*1024 {
		t.Fatalf("unexpected darwin disk: %+v", disk)
	}
}
