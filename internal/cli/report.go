package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

func (c *cli) reportCommand(fs *flag.FlagSet) func([]string) error {
	jobs := fs.String("jobs", "", "逗号分隔的任务 ID（最多 20 个）")
	out := fs.String("out", "", "CLI 本地保存路径，已有文件不覆盖")
	return func(args []string) error {
		if len(args) != 0 || *jobs == "" {
			return invalid("用法：report export --jobs ID1,ID2 [--out PATH]")
		}
		ids := strings.Split(*jobs, ",")
		if len(ids) > 20 {
			return invalid("排障包最多选择 20 个任务")
		}
		for i := range ids {
			ids[i] = strings.TrimSpace(ids[i])
			if ids[i] == "" {
				return invalid("任务 ID 不能为空")
			}
		}
		if err := checkDestination(*out); err != nil {
			return err
		}
		if err := c.ensureWorkspace(); err != nil {
			return err
		}
		var page protocol.ReportPage
		if err := c.call("reports.start", protocol.ReportParams{JobIDs: ids, WorkspaceID: c.workspaceID()}, &page, 120*time.Second); err != nil {
			return err
		}
		id := page.ID
		defer func() {
			cleanup := *c
			if err := cleanup.call("reports.close", protocol.ReportParams{ID: id}, nil, 5*time.Second); err != nil {
				fmt.Fprintln(c.errOut, "排障包会话清理失败：", err)
			}
		}()
		var text strings.Builder
		for {
			if text.Len()+len(page.Text) > 8<<20 {
				return protocol.Fail("PROTOCOL_MISMATCH", "排障包超过客户端上限")
			}
			text.WriteString(page.Text)
			if !page.HasMore {
				break
			}
			after := page.NextAfter
			page = protocol.ReportPage{}
			if err := c.call("reports.read", protocol.ReportParams{ID: id, After: after}, &page, 10*time.Second); err != nil {
				return err
			}
			if page.ID != id || page.NextAfter <= after {
				return protocol.Fail("PROTOCOL_MISMATCH", "排障包分页身份或游标错误")
			}
		}
		if *out != "" {
			if err := saveReport(*out, text.String()); err != nil {
				return err
			}
			if !c.json {
				_, err := fmt.Fprintf(c.errOut, "已保存脱敏排障包：%s（%s）\n", *out, page.Mode)
				return err
			}
			return c.emit(map[string]any{"path": *out, "mode": page.Mode, "redacted": true, "truncated": page.Truncated}, nil)
		}
		return c.emit(map[string]any{"text": text.String(), "mode": page.Mode, "redacted": true, "truncated": page.Truncated}, func() error { _, err := io.WriteString(c.out, text.String()); return err })
	}
}

// Reject obvious local errors before requesting remote data. Only the
// exclusive create below is authoritative if the destination changes.
func checkDestination(name string) error {
	if name == "" {
		return nil
	}
	if _, err := os.Lstat(name); err == nil {
		return fmt.Errorf("本地目标已存在：%s", name)
	} else if !os.IsNotExist(err) {
		return err
	}
	parent, err := os.Stat(filepath.Dir(name))
	if err != nil {
		return err
	}
	if !parent.IsDir() {
		return invalid("本地保存路径的父级不是目录")
	}
	return nil
}

// Only the CLI handles --out. Exclusive creation avoids replacing a symlink or
// existing shell configuration; a failed write removes the incomplete report.
func saveReport(name, text string) (err error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(name)
		}
	}()
	if _, err = io.WriteString(f, text); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
