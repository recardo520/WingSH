package sshconn

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"wingsh/internal/protocol"
)

const (
	linuxReadOnlyPulseCmd  = `sh -c 'printf -- "---STAT1---\n"; head -n 1 /proc/stat 2>/dev/null; (sleep 0.1 2>/dev/null || sleep 1); printf -- "---STAT2---\n"; head -n 1 /proc/stat 2>/dev/null; printf -- "---MEM---\n"; grep -E "^(MemTotal|MemAvailable|MemFree|Buffers|Cached):" /proc/meminfo 2>/dev/null; printf -- "---DISK---\n"; df -Pk / 2>/dev/null | tail -n 1'`
	darwinReadOnlyPulseCmd = `sh -c 'printf -- "---CPU---\n"; /usr/bin/top -l 2 -s 1 -n 0 2>/dev/null | grep "^CPU usage:" | tail -n 1; printf -- "---MEMTOTAL---\n"; /usr/sbin/sysctl -n hw.memsize 2>/dev/null; printf -- "---VMSTAT---\n"; /usr/bin/vm_stat 2>/dev/null; printf -- "---DISK---\n"; /bin/df -Pk / 2>/dev/null | tail -n 1'`
)

// InspectPulseReadOnly samples CPU, memory, and root disk usage via a pure
// read-only SSH command.
func (c *Connection) InspectPulseReadOnly(ctx context.Context) ([]byte, error) {
	var (
		cmd     string
		isLinux bool
	)
	switch {
	case strings.HasPrefix(c.Platform, "linux/"):
		cmd = linuxReadOnlyPulseCmd
		isLinux = true
	case strings.HasPrefix(c.Platform, "darwin/"):
		cmd = darwinReadOnlyPulseCmd
	default:
		return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "当前远端平台暂不支持只读即时状态采样: "+c.Platform)
	}

	admission, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	session, release, e := c.Session(admission)
	if e != nil {
		return nil, e
	}
	defer release()
	out := &limitBuffer{max: 64 << 10}
	stderr := &limitBuffer{max: 4096}
	session.Stdout = out
	session.Stderr = stderr
	done := make(chan error, 1)
	go func() { done <- session.Run(cmd) }()
	select {
	case e = <-done:
		if e != nil && len(out.Bytes()) == 0 {
			return nil, e
		}
	case <-ctx.Done():
		session.Close()
		return nil, ctx.Err()
	}

	var (
		res protocol.InspectResult
		err error
	)
	if isLinux {
		res, err = parseLinuxPulseOutput(string(out.Bytes()), time.Now().UTC())
	} else {
		res, err = parseDarwinPulseOutput(string(out.Bytes()), time.Now().UTC())
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

func splitProbeSections(raw string) map[string]string {
	sections := map[string]string{}
	cur := ""
	var buf strings.Builder
	flush := func() {
		if cur != "" {
			sections[cur] = strings.TrimSpace(buf.String())
		}
		buf.Reset()
	}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "---") && strings.HasSuffix(trimmed, "---") && len(trimmed) > 6 {
			flush()
			cur = strings.TrimSuffix(strings.TrimPrefix(trimmed, "---"), "---")
			continue
		}
		if cur != "" {
			if buf.Len() > 0 {
				buf.WriteByte('\n')
			}
			buf.WriteString(line)
		}
	}
	flush()
	return sections
}

func parseProcStatLine(line string) (total, idle uint64, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	for i, v := range fields[1:] {
		if i >= 8 {
			break
		}
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return total, idle, true
}

func parseDFRootLine(line string) (map[string]any, bool) {
	fields := strings.Fields(line)
	if len(fields) < 6 {
		return nil, false
	}
	n := len(fields)
	totalKB, err1 := strconv.ParseUint(fields[n-5], 10, 64)
	availKB, err2 := strconv.ParseUint(fields[n-3], 10, 64)
	if err1 != nil || err2 != nil || totalKB == 0 {
		return nil, false
	}
	return map[string]any{
		"mount":           fields[n-1],
		"total_bytes":     totalKB * 1024,
		"available_bytes": availKB * 1024,
	}, true
}

func parseLinuxPulseOutput(raw string, now time.Time) (protocol.InspectResult, error) {
	sec := splitProbeSections(raw)
	data := map[string]any{}

	if t1, i1, ok1 := parseProcStatLine(sec["STAT1"]); ok1 {
		if t2, i2, ok2 := parseProcStatLine(sec["STAT2"]); ok2 {
			if t2 > t1 && i2 >= i1 {
				pct := 100 * (1 - float64(i2-i1)/float64(t2-t1))
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
				data["cpu"] = map[string]any{"usage_percent": pct, "interval_ms": 100}
			} else if t2 == t1 && i2 == i1 {
				data["cpu"] = map[string]any{"usage_percent": 0.0, "interval_ms": 100}
			}
		}
	}

	memVals := map[string]uint64{}
	for _, line := range strings.Split(sec["MEM"], "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.HasSuffix(fields[0], ":") {
			if n, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
				memVals[strings.TrimSuffix(fields[0], ":")] = n * 1024
			}
		}
	}
	if total, ok := memVals["MemTotal"]; ok && total > 0 {
		if avail, hasAvail := memVals["MemAvailable"]; hasAvail {
			data["memory"] = map[string]any{"total_bytes": total, "available_bytes": avail}
		} else if free, hasFree := memVals["MemFree"]; hasFree {
			avail := free + memVals["Buffers"] + memVals["Cached"]
			if avail > total {
				avail = total
			}
			data["memory"] = map[string]any{"total_bytes": total, "available_bytes": avail}
		}
	}

	if disk, ok := parseDFRootLine(sec["DISK"]); ok {
		data["disk"] = disk
	}

	if len(data) == 0 {
		return protocol.InspectResult{}, protocol.Fail("INSPECTION_FAILED", "未能解析远端 Linux 状态输出")
	}
	return protocol.InspectResult{
		Kind:      "pulse",
		State:     "ok",
		SampledAt: now,
		Data:      data,
	}, nil
}

func parseDarwinPulseOutput(raw string, now time.Time) (protocol.InspectResult, error) {
	sec := splitProbeSections(raw)
	data := map[string]any{}

	if cpuLine := strings.TrimSpace(sec["CPU"]); strings.HasPrefix(cpuLine, "CPU usage:") {
		data["cpu"] = map[string]any{"summary": cpuLine}
	}
	if total, err := strconv.ParseUint(strings.TrimSpace(sec["MEMTOTAL"]), 10, 64); err == nil && total > 0 {
		mem := map[string]any{"total_bytes": total}
		if vmstat := strings.TrimSpace(sec["VMSTAT"]); vmstat != "" {
			mem["page_statistics"] = vmstat
		}
		data["memory"] = mem
	}
	if disk, ok := parseDFRootLine(sec["DISK"]); ok {
		data["disk"] = disk
	}

	if len(data) == 0 {
		return protocol.InspectResult{}, protocol.Fail("INSPECTION_FAILED", "未能解析远端 macOS 状态输出")
	}
	return protocol.InspectResult{
		Kind:      "pulse",
		State:     "ok",
		SampledAt: now,
		Data:      data,
	}, nil
}
