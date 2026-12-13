package core

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/sftptransfer"
)

func TestDesktopChangesCoalesceWithoutLosingWakeups(t *testing.T) {
	c := &Core{changed: make(chan struct{}), desktopReady: make(chan struct{}, 1)}
	ch := c.Changed()
	c.signalProgress("same", protocol.FileEvidence{Transferred: 1})
	select {
	case <-ch:
	default:
		t.Fatal("non-desktop observer missed change")
	}
	select {
	case <-c.DesktopReady():
	default:
		t.Fatal("missing desktop wakeup")
	}
	c.signalProgress("same", protocol.FileEvidence{Transferred: 2})
	c.signalDomains(SnapshotDomains{Privacy: true})
	c.signalDomains(SnapshotDomains{Connections: true})
	first := c.TakeDesktopChanges()
	if first.Seq != 1 || first.Full || first.Domains != (SnapshotDomains{Privacy: true, Connections: true}) || len(first.Progress) != 1 || first.Progress["same"].Transferred != 2 {
		t.Fatal(first)
	}
	select {
	case <-c.DesktopReady():
		t.Fatal("extra wakeup")
	default:
	}
	c.signalProgress("same", protocol.FileEvidence{Transferred: 3})
	select {
	case <-c.DesktopReady():
	default:
		t.Fatal("change during emit lost")
	}
	c.signalDomains(SnapshotDomains{Jobs: true})
	second := c.TakeDesktopChanges()
	if second.Seq != 2 || !second.Domains.Jobs || second.Progress != nil || first.Progress["same"].Transferred != 2 {
		t.Fatal(first, second)
	}
	for i := range 1000 {
		c.signalProgress(fmt.Sprint(i), protocol.FileEvidence{})
	}
	if overflow := c.TakeDesktopChanges(); !overflow.Domains.Jobs || overflow.Progress != nil {
		t.Fatal("unbounded progress backlog")
	}
	c.signal()
	c.signalProgress("same", protocol.FileEvidence{})
	if change := c.TakeDesktopChanges(); !change.Full || change.Progress != nil {
		t.Fatal(change)
	}
}

func TestDesktopTerminalLoadAndConcurrentCancellation(t *testing.T) {
	c := securityCore(t)
	var terminals []*liveTerminal
	var tasks []*task
	for i := range 20 {
		term, host := attachTestTerminal(t, c, "auto", false)
		terminals = append(terminals, term)
		if i >= 8 {
			continue
		}
		tasks = append(tasks, privateTask(t, c, host))
	}
	if n := c.ActiveCount(); n != 28 {
		t.Fatal(n)
	}
	done := make(chan error, len(tasks))
	start := time.Now()
	for _, task := range tasks {
		go func(id string) { _, err := c.Cancel(id, true); done <- err }(task.job.ID)
	}
	page, err := c.TerminalList(protocol.ListParams{Limit: 10}, true)
	if err != nil || len(page.Items) != 10 || page.NextPageToken == "" {
		t.Fatal(err, page.NextPageToken)
	}
	next, err := c.TerminalList(protocol.ListParams{Limit: 10, PageToken: page.NextPageToken}, true)
	if err != nil || len(next.Items) != 10 || next.NextPageToken != "" || next.Items[0].ID <= page.Items[9].ID {
		t.Fatal("terminal pagination", err)
	}
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for _, task := range tasks {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-deadline.C:
			t.Fatal("cancellation stalled")
		}
		select {
		case <-task.cancel:
		case <-deadline.C:
			t.Fatal("missing cancellation")
		}
	}
	t.Logf("20 terminal views, 8 in-memory task cancellations: %s", time.Since(start))
	for _, term := range terminals {
		if _, err := c.TerminalClose(term.view.ID, true); err != nil {
			t.Fatal(err)
		}
		c.finishTerminal(term, nil, true)
		if err := c.TerminalForget(term.view.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, task := range tasks {
		if !c.finishExec(task, context.Canceled, "user", false) {
			t.Fatal("failed to persist cancellation")
		}
	}
	if page, err := c.TerminalList(protocol.ListParams{}, true); err != nil || len(page.Items) != 0 {
		t.Fatal("forgotten terminals retained", err)
	}
	if n := c.ActiveCount(); n != 0 {
		t.Fatal("completed resources still active", n)
	}
}

// Use a loopback transport, not the platform-dependent remote deployment protocol.
// The first write starts an independent log producer; no sleeps to force overlap.
func TestDesktopTransferWithConcurrentArchive(t *testing.T) {
	h := startSFTPLoopback(t, "auto", 3)
	c := h.core
	enablePrivacy(t, c, h.host, false)
	worker := privateTask(t, c, h.host)
	worker.outputLog = c.db.BeginOutput(worker.job)
	data := bytes.Repeat([]byte("file-block-12345"), 1<<20)
	path := filepath.Join(h.localDir, "parallel.bin")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	const count = 256
	block := []byte("PASSWORD=fixture-sensitive\n" + strings.Repeat("log output\n", 100))
	done := make(chan struct{})
	var start sync.Once
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.OnChunkHook = func(protocol.SFTPTransferView, int64) error {
			start.Do(func() {
				c.appendOutput(worker, "stdout", block)
				go func() {
					defer close(done)
					for i := 1; i < count; i++ {
						c.appendOutput(worker, "stdout", block)
					}
				}()
			})
			return nil
		}
	})
	transfer, err := c.SFTPUpload(protocol.SFTPUploadParams{ConnectionID: h.connID, LocalPath: path, RemoteDir: h.remoteHome})
	if err != nil {
		t.Fatal(err)
	}
	result := waitTransferState(t, c, h.host.ID, transfer.ID, "completed", "failed", "canceled")
	if result.State != "completed" {
		t.Fatal(result.State, result.Error)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("output producer stalled")
	}
	if got, err := os.ReadFile(filepath.Join(h.remoteHome, "parallel.bin")); err != nil || !bytes.Equal(got, data) {
		t.Fatal("transfer content mismatch", err)
	}
	if !c.finishExec(worker, nil, "natural", true) {
		t.Fatal("log task did not finish")
	}
	if err := c.db.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	status, err := c.db.OutputLogStatus(t.Context(), worker.job.ID)
	if err != nil || status.CommittedSeq != count || status.MissingFrom != 0 || status.State != "complete" {
		t.Fatal(status, err)
	}
	page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || !page.Redacted || strings.Contains(outputText(page), "fixture-sensitive") || !strings.Contains(outputText(page), "sx-") {
		t.Fatal("privacy projection failed", err)
	}
	if c.SFTPClearTransfers(h.host.ID) != 1 || len(c.SFTPTransfers(h.host.ID).Items) != 0 {
		t.Fatal("finished transfer not released")
	}
	t.Logf("verified upload=%d bytes, committed=%d events (%d bytes)", len(data), status.CommittedSeq, status.SavedBytes)
}
