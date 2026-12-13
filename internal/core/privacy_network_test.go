package core

import (
	"strings"
	"testing"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func TestManagedNetworkTargetsReachAIOutputWithoutHidingMetadata(t *testing.T) {
	c := securityCore(t)
	hop, err := c.SaveHost(HostInput{Name: "jump", Address: "bastion.example.com", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := c.SaveHost(HostInput{Name: "target", Address: "prod.example.com", User: "tester", Policy: "confirm", SSH: &protocol.SSHSettings{JumpHostID: hop.ID}})
	if err != nil {
		t.Fatal(err)
	}
	privacy := store.DefaultPrivacy()
	privacy.Mode = "rules"
	privacy.Network = true
	privacy.HideHostMeta = false
	if _, err = c.SaveAppPrivacy(privacy); err != nil {
		t.Fatal(err)
	}
	worker := privateTask(t, c, h)
	input := "prod.example.com bastion.example.com github.com java.lang.Thread.run\n"
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: input, Data: []byte(input)})
	page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil {
		t.Fatal(err)
	}
	got := outputText(page)
	if strings.Contains(got, h.Address) || strings.Contains(got, hop.Address) || !strings.Contains(got, "github.com java.lang.Thread.run") {
		t.Fatal("AI output target scope incorrect", got)
	}
	state := c.snapshotPrivacy(h.ID)
	restored, _, err := state.engine.Map.Restore(got, h.ID, 4096)
	if err != nil || restored != input {
		t.Fatal("AI output no longer restores", restored, err)
	}
	file, err := state.engine.FilterFile(t.Context(), input)
	if err != nil || file != got {
		t.Fatal("file and task target aliases differ", file, got, err)
	}
	gui, err := c.Output(protocol.ListParams{ID: worker.job.ID, Raw: true}, true)
	if err != nil || (len(gui.Events) == 0 || !strings.Contains(gui.Events[0].Text, h.Address)) {
		t.Fatal("desktop plaintext changed", gui, err)
	}

	// End the fixture task before editing its connection target.
	c.mu.Lock()
	worker.job.State = "succeeded"
	c.mu.Unlock()
	if err := c.db.SaveJob(worker.job, "fixture completed", nil); err != nil {
		t.Fatal(err)
	}
	// Changing a jump address must rebuild dependent task projections and caches.
	beforeEpoch := state.epoch
	hop, err = c.SaveHost(HostInput{ID: hop.ID, Name: hop.Name, Address: "new-bastion.example.com", User: hop.User, Policy: hop.Policy})
	if err != nil {
		t.Fatal(err)
	}
	state = c.snapshotPrivacy(h.ID)
	if state.epoch == beforeEpoch {
		t.Fatal("target edit did not invalidate cached projections")
	}
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: hop.Address + "\n", Data: []byte(hop.Address + "\n")})
	page, err = c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || strings.Contains(outputText(page), hop.Address) {
		t.Fatal("updated jump address leaked", page, err)
	}

	beforeEpoch = state.epoch
	_, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: h.Policy, SSH: &protocol.SSHSettings{}})
	if err != nil {
		t.Fatal(err)
	}
	if c.snapshotPrivacy(h.ID).epoch == beforeEpoch {
		t.Fatal("jump chain removal did not invalidate projections")
	}
}
