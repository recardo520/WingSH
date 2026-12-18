package cli

import (
	"flag"
	"fmt"
	"time"

	"wingsh/internal/protocol"
)

type pendingRow struct {
	protocol.PendingItem
	Recovery recoveryInfo `json:"recovery"`
}

func secretReview(stage, id string) recoveryInfo {
	return recoveryInfo{Stage: stage, Admission: "accepted", Next: "query_secret_request", Manual: true, WaitFor: "secret_review", RequestID: id}
}

func (c *cli) pendingRecovery(v protocol.PendingItem) (recoveryInfo, error) {
	r := recoveryInfo{Stage: "pending.list", Admission: "accepted", Next: "check_desktop", Manual: true}
	if v.ID == "" || v.State == "" || (v.HostID == "" && v.Kind != "secret_request") || (v.HostID != "" && !c.hostInScope(v.HostID)) {
		return recoveryInfo{}, protocol.Fail("PROTOCOL_MISMATCH", "待办记录缺少标识或不在当前范围")
	}
	switch v.Kind {
	case "job":
		job := protocol.Job{ID: v.ID, State: v.State}
		if j := c.jobRecovery(job); j != nil && job.Unresolved() {
			return *j, nil
		}
	case "secret_request":
		if v.Environment != "" && v.State == "pending" {
			return secretReview(r.Stage, v.ID), nil
		}
	case "terminal":
		r.TerminalID, r.Next, r.Manual = v.ID, "check_terminal", false
		return r, nil
	case "connection_request":
		r.RequestID, r.WaitFor = v.ID, "connection_approval"
		return r, nil
	case "connection":
		r.WaitFor = "connection_auth"
		return r, nil
	case "terminal_request":
		r.RequestID, r.WaitFor = v.ID, "terminal_approval"
		return r, nil
	}
	return recoveryInfo{}, protocol.Fail("PROTOCOL_MISMATCH", "当前 CLI 无法识别待办记录，请核对桌面版本")
}

func (c *cli) pendingCommand(fs *flag.FlagSet) func([]string) error {
	limit := fs.Int("limit", 50, "每页 1–200 项")
	token := fs.String("page-token", "", "上一页 next_page_token")
	return func(args []string) error {
		if len(args) != 0 || *limit < 1 || *limit > 200 {
			return invalid("pending 不接受位置参数，limit 必须为 1–200")
		}
		if err := c.ensureWorkspace(); err != nil {
			return err
		}
		var page protocol.Page[protocol.PendingItem]
		if err := c.call("pending.list", protocol.ListParams{WorkspaceID: c.workspaceID(), Limit: *limit, PageToken: *token}, &page, 10*time.Second); err != nil {
			return err
		}
		if page.Items == nil || len(page.Items) > *limit || page.NextPageToken != "" && (len(page.Items) == 0 || page.NextPageToken == *token) {
			return protocol.Fail("PROTOCOL_MISMATCH", "待办分页无效，不能确认操作状态")
		}
		out := protocol.Page[pendingRow]{Items: make([]pendingRow, 0, len(page.Items)), NextPageToken: page.NextPageToken, Redacted: c.redacted || page.Redacted}
		for _, v := range page.Items {
			r, err := c.pendingRecovery(v)
			if err != nil {
				return err
			}
			out.Items = append(out.Items, pendingRow{v, r})
		}
		return c.emit(out, func() error {
			fmt.Fprintln(c.errOut, "仅列出当前可见的待办；不转移控制权，未列出不代表未执行。")
			for _, v := range out.Items {
				if _, err := fmt.Fprintln(c.out, v.Kind, v.ID, v.State, v.HostID, v.Environment, v.Recovery.hint()); err != nil {
					return err
				}
			}
			if out.NextPageToken != "" {
				_, err := fmt.Fprintln(c.errOut, "next_page_token="+out.NextPageToken)
				return err
			}
			return nil
		})
	}
}
