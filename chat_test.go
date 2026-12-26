package main

import "testing"

// agentpad's text chat: agentpad-chat (10) runs agentpad-engine (11), which
// runs Claude Code (12), which runs a claude -p (13) of its own.
func TestFindsTheClaudeUnderAChat(t *testing.T) {
	kids := parseChildren("  10     1\n   11 10\n12 11\n 13 12\n9 1\njunk\n")
	sessions := map[int]session{12: {SessionID: "chat", Kind: "interactive"}, 13: {SessionID: "print", Kind: "print"}}
	read := func(pid int) (session, bool) { s, ok := sessions[pid]; return s, ok }
	if s, ok := nearestSession(10, kids, read); !ok || s.SessionID != "chat" {
		t.Errorf("got %+v %v", s, ok)
	}
	if s, ok := nearestSession(9, kids, read); ok {
		t.Errorf("a pane without Claude found %+v", s)
	}
	if s, ok := nearestSession(12, kids, read); ok {
		t.Errorf("claude -p isn't the pane's Claude: %+v", s)
	}
}

func TestNoMovingAChat(t *testing.T) {
	a := &app{claudeBlock: "block:1", host: &claudeHost{s: session{Entry: "cli"}}}
	if !a.canMove() {
		t.Error("Claude Code at its prompt can move")
	}
	a.host = &claudeHost{s: session{Entry: "sdk-ts"}}
	if a.canMove() {
		t.Error("a chat over the SDK has no prompt for /cd")
	}
}
