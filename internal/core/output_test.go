package core

import (
	"bytes"
	"encoding/json"
	"testing"

	"wingsh/internal/protocol"
)

func TestInvalidUTF8OutputStillAdvancesCursor(t *testing.T) {
	tsk := &task{job: protocol.Job{ID: "j", HostID: "h"}}
	c := &Core{hostState: hostRuntime{hosts: map[string]protocol.Host{"h": {ID: "h", Policy: "confirm"}}}, jobState: jobRuntime{tasks: map[string]*task{"j": tsk}}}
	c.appendOutput(tsk, "stdout", bytes.Repeat([]byte{255}, 16<<10))
	page, err := c.Output(protocol.ListParams{ID: "j"}, false)
	if err != nil || len(page.Events) != 1 || page.NextAfter != 1 || !page.Events[0].DecodeError {
		t.Fatalf("cursor did not advance: %+v %v", page, err)
	}
	payload, err := json.Marshal(page)
	if err != nil || len(payload) > 1<<20 {
		t.Fatalf("unbounded response %d %v", len(payload), err)
	}
}
func TestControlOutputResponseIsBounded(t *testing.T) {
	tsk := &task{job: protocol.Job{ID: "j", HostID: "h"}}
	c := &Core{hostState: hostRuntime{hosts: map[string]protocol.Host{"h": {ID: "h", Policy: "confirm"}}}, jobState: jobRuntime{tasks: map[string]*task{"j": tsk}}}
	for range 200 {
		c.appendOutput(tsk, "stdout", []byte{0})
	}
	page, err := c.Output(protocol.ListParams{ID: "j"}, false)
	if err != nil || len(page.Events) != 128 || !page.HasMore {
		t.Fatalf("event bound %+v %v", page, err)
	}
	next, err := c.Output(protocol.ListParams{ID: "j", After: page.NextAfter}, false)
	if err != nil || len(next.Events) != 72 || next.HasMore {
		t.Fatalf("second page %+v %v", next, err)
	}
}
