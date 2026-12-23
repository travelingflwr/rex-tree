package main

import "testing"

func TestHostBusy(t *testing.T) {
	a := &app{claudeBlock: "block:c"}
	a.ag.scan.agents = []*agent{{Block: "block:other", State: "working"}, {Block: "block:c", State: "done"}}
	if a.hostBusy() != "" {
		t.Error("another agent working doesn't make Claude busy")
	}
	a.ag.scan.agents[1].State = "working"
	if a.hostBusy() != "working" {
		t.Error("Claude working is busy")
	}
	a.ag.scan.agents[1].State = "blocked"
	if a.hostBusy() != "waiting on you" {
		t.Error("Claude waiting on you is busy")
	}
}

func TestCanMove(t *testing.T) {
	a := &app{claudeBlock: "block:c"}
	if a.canMove() {
		t.Error("no agent: nothing to move")
	}
	a.host = &claudeHost{}
	if !a.canMove() {
		t.Error("Claude can move")
	}
	if cdArg("/a b") != `"/a b"` || cdArg("/ab") != "/ab" {
		t.Error("a folder with a space is quoted")
	}
}
