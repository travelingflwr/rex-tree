package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
)

// How often the tree asks Rex about agents, and looks for their transcripts.
const (
	agentsEvery = 2 * time.Second
	logsEvery   = 20 * time.Second
)

// Agent state colors and marks.
var agentLook = map[string]struct{ mark, style, word string }{
	"blocked": {"▲", "1;38;2;224;108;117", "needs you"},
	"error":   {"✖", "38;2;224;108;117", "failed"},
	"working": {"●", "38;2;86;182;194", "working"},
	"done":    {"✔", "38;2;152;195;121", "done"},
	"idle":    {"○", "38;2;92;99;112", "idle"},
}

// cOther marks files another agent edited.
const cOther = "38;2;86;182;194"

// agentsState is what the tree knows about the other agents.
type agentsState struct {
	scan   agentScan
	ch     chan agentScan
	busy   bool
	due    time.Time
	logs   map[string]*agentLog // by pane
	logsAt time.Time
	edits  map[string]otherEdit // files other agents edited, by path
	view   bool                 // the agents list is showing
	cur    int
}

func (a *app) self() string { return os.Getenv("REX_BLOCK") }

// isHost is the agent the tree stands beside.
func (a *app) isHost(g *agent) bool { return g.Block == a.claudeBlock || g.Block == a.self() }

// pollAgents starts a scan when one is due.
func (a *app) pollAgents() {
	if a.ag.busy || time.Now().Before(a.ag.due) {
		return
	}
	a.ag.busy = true
	a.ag.due = time.Now().Add(agentsEvery)
	self := a.self()
	go func() {
		s, ok := scanAgents(self)
		if !ok {
			s.at = time.Time{}
		}
		a.ag.ch <- s
	}()
}

// gotAgents takes a finished scan.
func (a *app) gotAgents(s agentScan) {
	a.ag.busy = false
	if s.at.IsZero() {
		return // Rex didn't answer; keep the last look
	}
	a.ag.scan = s
	a.needsDraw = true
}

// inTree is true when p is the tree's folder or inside it.
func (a *app) inTree(p string) bool {
	return p == a.rootDir || strings.HasPrefix(p, a.rootDir+string(filepath.Separator))
}

// others are the agents the tree marks: every agent but the one beside it.
func (a *app) others() []*agent {
	var out []*agent
	for _, g := range a.ag.scan.agents {
		if !a.isHost(g) {
			out = append(out, g)
		}
	}
	return out
}

// followLogs reads the other agents' transcripts for the files they edit.
// The host's own edits come from the shimmer, unless it isn't Claude.
func (a *app) followLogs() {
	if a.ag.edits == nil {
		a.ag.edits = map[string]otherEdit{}
		a.ag.logs = map[string]*agentLog{}
	}
	look := time.Since(a.ag.logsAt) > logsEvery
	if look {
		a.ag.logsAt = time.Now()
	}
	seen := map[string]bool{}
	for _, g := range a.ag.scan.agents {
		// Agents edit outside their folder too, so every one is followed,
		// and only the edits that land in the tree count.
		if a.isHost(g) && a.sess.SessionID != "" {
			continue
		}
		seen[g.Block] = true
		l := a.ag.logs[g.Block]
		if l == nil || look {
			key, paths := transcriptsOf(g)
			if l == nil || key != l.key {
				l = &agentLog{block: g.Block, app: g.App, key: key, cwd: g.Cwd}
				a.ag.logs[g.Block] = l
			}
			for _, p := range paths {
				if !hasTail(l.tails, p) {
					l.tails = append(l.tails, &tail{path: p})
				}
			}
		}
		who := g.name()
		for _, t := range l.tails {
			for _, line := range t.lines() {
				var paths []string
				var at time.Time
				if l.app == "codex" {
					paths, at = codexEdits(line, l)
				} else {
					paths, at = claudeEdits(line)
				}
				for _, p := range paths {
					if a.inTree(p) && time.Since(at) < dotFor {
						if old, ok := a.ag.edits[p]; !ok || at.After(old.at) {
							a.ag.edits[p] = otherEdit{who: who, at: at}
							a.needsDraw = true
						}
					}
				}
			}
		}
	}
	for b := range a.ag.logs {
		if !seen[b] {
			delete(a.ag.logs, b)
		}
	}
	for p, e := range a.ag.edits {
		if time.Since(e.at) > dotFor {
			delete(a.ag.edits, p)
			a.needsDraw = true
		}
	}
}

func hasTail(ts []*tail, p string) bool {
	for _, t := range ts {
		if t.path == p {
			return true
		}
	}
	return false
}

// badge is the mark after a folder's name: the agents working in it, or, for
// a closed folder, in anything inside it. The one that most needs you shows.
func (a *app) badge(n *node) (string, string) {
	if !n.dir {
		return "", ""
	}
	best := ""
	for _, g := range a.others() {
		if g.Cwd == n.path || (!n.open && strings.HasPrefix(g.Cwd, n.path+string(filepath.Separator))) {
			if st := g.shownState(); best == "" || stateRank[st] < stateRank[best] {
				best = st
			}
		}
	}
	if best == "" {
		return "", ""
	}
	l := agentLook[best]
	return l.mark, l.style
}

// agentsLine is the row under the branch: the agents in the tree, by state.
func (a *app) agentsLine(w int) string {
	count := map[string]int{}
	n := 0
	for _, g := range a.others() {
		if a.inTree(g.Cwd) {
			count[g.shownState()]++
			n++
		}
	}
	var l line
	if n == 0 {
		if len(a.others()) > 0 {
			l.add(cFaint, truncate(fmt.Sprintf(" %d agents elsewhere · a: list", len(a.others())), w))
		}
		return l.b.String()
	}
	word := "agents"
	if n == 1 {
		word = "agent"
	}
	l.add(cMuted, fmt.Sprintf(" %d %s here ", n, word))
	for _, st := range []string{"blocked", "error", "working", "done", "idle"} {
		if c := count[st]; c > 0 {
			look := agentLook[st]
			l.add(look.style, look.mark+strconv.Itoa(c)+" ")
		}
	}
	l.right(cFaint, "a", w-1)
	return l.b.String()
}

// agentRows lists every other agent: the ones in this tree first.
func (a *app) agentRows() []*agent {
	var here, rest []*agent
	for _, g := range a.others() {
		if a.inTree(g.Cwd) {
			here = append(here, g)
		} else {
			rest = append(rest, g)
		}
	}
	return append(here, rest...)
}

func (a *app) agentLines(w, body int) []string {
	rows := a.agentRows()
	var out []string
	if len(rows) == 0 {
		var l line
		l.add(cMuted, " No other agents are running in Rex.")
		out = append(out, l.b.String())
	}
	if a.ag.cur >= len(rows) {
		a.ag.cur = max(0, len(rows)-1)
	}
	start := 0
	if a.ag.cur >= body-1 {
		start = a.ag.cur - body + 2
	}
	for i := start; i < len(rows) && len(out) < body-1; i++ {
		g := rows[i]
		look := agentLook[g.shownState()]
		l := line{sel: i == a.ag.cur}
		l.add(look.style, " "+look.mark+" ")
		where := relTo(a.rootDir, g.Cwd)
		if !a.inTree(g.Cwd) {
			where = shortHome(g.Cwd)
		} else if g.Cwd == a.rootDir {
			where = "."
		}
		tag := g.short() + " · " + where
		l.add("", truncate(g.name(), w-l.w-runewidth.StringWidth(tag)-3))
		l.right(cMuted, truncate(tag, w-l.w-2), w-1)
		l.pad(w)
		out = append(out, l.b.String())
	}
	for len(out) < body-1 {
		out = append(out, "")
	}
	var hint line
	hint.add(cFaint, truncate(" enter: go there · i: mark read · esc: back", w))
	return append(out, hint.b.String())
}

func shortHome(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home) {
		return "~" + p[len(home):]
	}
	return p
}

func (a *app) agentKey(k key) {
	rows := a.agentRows()
	switch k.name {
	case "esc", "q", "a", "left", "h":
		a.ag.view = false
	case "up", "k":
		a.ag.cur = max(0, a.ag.cur-1)
	case "down", "j", "tab":
		a.ag.cur = min(len(rows)-1, a.ag.cur+1)
	case "enter", "right", "l":
		if a.ag.cur < len(rows) {
			a.ag.view = false
			a.jump(rows[a.ag.cur])
		}
	case "i":
		if a.ag.cur < len(rows) {
			a.markRead(rows[a.ag.cur])
		}
	case "click":
		i := k.y - headLines - 1
		if i >= 0 && i < len(rows) {
			a.ag.cur = i
			a.ag.view = false
			a.jump(rows[i])
		}
	}
}

// openAgents shows the agents list, on the agent of the selected folder.
func (a *app) openAgents() {
	a.ag.view, a.ag.cur = true, 0
	if a.cur < 0 || a.cur >= len(a.rows) {
		return
	}
	n := a.rows[a.cur]
	for i, g := range a.agentRows() {
		if g.Cwd == n.path || strings.HasPrefix(g.Cwd, n.path+string(filepath.Separator)) {
			a.ag.cur = i
			return
		}
	}
}

// jump goes to an agent's pane, in whichever session and tab it is, with a
// tree on its left. Rex moves the focus, and the app that uses this tree
// shows that tab.
func (a *app) jump(g *agent) {
	if g.Placement != "placed" {
		a.say(g.name() + " is out of sight, behind a file it opened")
		return
	}
	if exe, err := os.Executable(); err == nil {
		dir := g.Cwd
		if top := gitTop(dir); top != "" {
			dir = top
		}
		exec.Command(exe, "open", "--block", g.Block, "--side", "left", "--agent-pid", strconv.Itoa(g.PID), dir).Run()
	}
	if _, err := rex("focus", "-s", g.SessionID, g.Block); err != nil {
		a.say(err.Error())
		return
	}
	shown := false
	for _, c := range a.clients() {
		body, _ := json.Marshal(map[string]any{
			"client_id": c, "action": "session.select",
			"args": map[string]string{"session_id": g.SessionID, "window_id": g.Window},
		})
		if _, err := rex("api", "call", "client.perform", string(body)); err == nil {
			shown = true
		}
	}
	if !shown {
		a.say("Focused " + g.name() + "; switch to its tab in Rex")
		return
	}
	a.say("Went to " + g.name())
}

// clients are the apps to show the jump in: the one that owns the tree's
// pane, or else every Rex app connected.
func (a *app) clients() []string {
	if c := a.ag.scan.owner; c != "" {
		return []string{c}
	}
	out, err := rex("api", "call", "client.list")
	if err != nil {
		return nil
	}
	var v struct {
		Clients []struct {
			ID   string `json:"client_id"`
			Info struct {
				Kind string `json:"kind"`
			} `json:"info"`
		} `json:"clients"`
	}
	json.Unmarshal(out, &v)
	var ids []string
	for _, c := range v.Clients {
		if c.Info.Kind == "app" {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// markRead tells Rex that a done agent's result was read, so it shows as
// idle. The agent never says so itself, so the tree writes the idle report
// to the agent's terminal, where Rex reads it like any other report.
func (a *app) markRead(g *agent) {
	if g.State != "done" {
		a.say(g.name() + " isn't done")
		return
	}
	tty, err := exec.Command("ps", "-o", "tty=", "-p", strconv.Itoa(g.PID)).Output()
	t := strings.TrimSpace(string(tty))
	if err != nil || t == "" || strings.HasPrefix(t, "?") {
		a.say("No terminal found for " + g.name())
		return
	}
	f, err := os.OpenFile("/dev/"+t, os.O_WRONLY, 0)
	if err != nil {
		a.say(err.Error())
		return
	}
	defer f.Close()
	if _, err := f.WriteString("\x1b]7501;state=idle:app=" + g.App + "\x1b\\"); err != nil {
		a.say(err.Error())
		return
	}
	g.State = "idle"
	a.ag.due = time.Now().Add(300 * time.Millisecond)
	a.say("Marked " + g.name() + " as read")
}

// otherFooter names the agent that edited the selected file, if another did.
func (a *app) otherFooter(w int) (string, bool) {
	if a.cur < 0 || a.cur >= len(a.rows) {
		return "", false
	}
	e, ok := a.ag.edits[a.rows[a.cur].path]
	if !ok {
		return "", false
	}
	var l line
	ago := " · " + shortAge(time.Since(e.at))
	l.add(cOther, " Edited by ")
	l.add(cText, truncate(e.who, w-l.w-runewidth.StringWidth(ago)-1))
	l.add(cMuted, ago)
	return l.b.String(), true
}

func (a *app) otherSelected() bool {
	return a.cur >= 0 && a.cur < len(a.rows) && a.ag.edits[a.rows[a.cur].path].who != ""
}
