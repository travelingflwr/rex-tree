package main

// Moving Claude: a folder's menu can send Claude there with /cd, which the
// tree then follows as it does any /cd.

import (
	"strings"
	"time"
)

// canMove is true when the agent beside the tree has /cd: Claude Code at
// its own prompt. Codex has none, and neither has a chat over the SDK.
func (a *app) canMove() bool {
	c, ok := a.host.(*claudeHost)
	return ok && !c.s.viaSDK() && a.claudeBlock != ""
}

// hostBusy says what Claude is doing, when it's something the tree mustn't
// type over: working on a turn, or waiting on you.
func (a *app) hostBusy() string {
	for _, g := range a.ag.scan.agents {
		if !a.isHost(g) {
			continue
		}
		switch g.State {
		case "working":
			return "working"
		case "blocked":
			return "waiting on you"
		}
	}
	return ""
}

// cdArg is a folder as /cd takes it.
func cdArg(p string) string {
	if strings.ContainsAny(p, " \t") {
		return `"` + p + `"`
	}
	return p
}

// moveHost types /cd and Enter into Claude's prompt, when Claude is free.
func (a *app) moveHost(p string) {
	if !a.canMove() {
		return
	}
	if why := a.hostBusy(); why != "" {
		a.say(a.hostName() + " is " + why + ": try again when it's done")
		return
	}
	if a.host.cwd() == p {
		a.say(a.hostName() + " is already in " + shortHome(p))
		return
	}
	if _, err := rex("send", "-b", a.claudeBlock, "/cd "+cdArg(p)); err != nil {
		a.say(err.Error())
		return
	}
	time.Sleep(150 * time.Millisecond) // let the prompt take it in before Enter
	if _, err := rex("send-key", "-b", a.claudeBlock, "enter"); err != nil {
		a.say(err.Error())
		return
	}
	a.say("Moving " + a.hostName() + " to " + shortHome(p))
}
