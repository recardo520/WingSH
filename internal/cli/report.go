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
	jobs := fs.String("jobs", "", "Comma-separated job IDs (up to 20)")
	out := fs.String("out", "", "New local destination; never overwrites existing files")
	return func(args []string) error {
		if len(args) != 0 || *jobs == "" {
			return invalid("Usage: report export --jobs ID1,ID2 [--out PATH]")
		}
		ids := strings.Split(*jobs, ",")
		if len(ids) > 20 {
			return invalid("Select at most 20 jobs per report")
		}
		for i := range ids {
			ids[i] = strings.TrimSpace(ids[i])
			if ids[i] == "" {
				return invalid("Job ID cannot be empty")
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
				fmt.Fprintln(c.errOut, "Failed to clean up report session: ", err)
			}
		}()
		var text strings.Builder
		for {
			if text.Len()+len(page.Text) > 8<<20 {
				return protocol.Fail("PROTOCOL_MISMATCH", "Report exceeds client limit")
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
				return protocol.Fail("PROTOCOL_MISMATCH", "Invalid report identity or page cursor")
			}
		}
		if *out != "" {
			if err := saveReport(*out, text.String()); err != nil {
				return err
			}
			if !c.json {
				_, err := fmt.Fprintf(c.errOut, "Saved redacted report: %s (%s)\n", *out, page.Mode)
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
		return fmt.Errorf("Local destination exists: %s", name)
	} else if !os.IsNotExist(err) {
		return err
	}
	parent, err := os.Stat(filepath.Dir(name))
	if err != nil {
		return err
	}
	if !parent.IsDir() {
		return invalid("Local destination parent is not a directory")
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
