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

// Agent states, as Plumage draws them everywhere: a shape and a color each,
// what wants you first. The two that want a person are loud (bold).
var agentLook = map[string]struct {
	mark, style, title string
	loud               bool
}{
	"blocked": {"◆", "1;35", "Needs you", true},
	"error":   {"✖", "1;31", "Trouble", true},
	"working": {"◐", "33", "Working", false},
	"done":    {"●", "32", "Done", false},
	"idle":    {"○", "34", "Idle", false},
}

// stateOrder is the order states show in: what wants you first.
var stateOrder = []string{"blocked", "error", "working", "done", "idle"}

// spinFrames turn while an agent works (Plumage's spinner).
var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// markOf is a state's mark; a working agent's spins.
func markOf(state string) string {
	if state == "working" {
		return spinFrames[time.Now().UnixMilli()/100%int64(len(spinFrames))]
	}
	return agentLook[state].mark
}

// pill is a fill of color with round ends: only for what wants a person.
// Without Nerd Font glyphs, it's square.
func (l *line) pill(style, s string, round bool) {
	color := strings.TrimPrefix(strings.ReplaceAll(style, "1;", ""), "1")
	if round {
		l.add(color, "\ue0b6")
	} else {
		s = " " + s + " "
	}
	l.add("1;7;"+color, s)
	if round {
		l.add(color, "\ue0b4")
	}
}

// cOther marks files another agent edited.
const cOther = "36"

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
	start  int  // the first line of the list that shows
	moving bool // an agent is working: its mark spins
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
	a.ag.moving = false
	for _, g := range a.others() {
		if g.shownState() == "working" {
			a.ag.moving = true
		}
	}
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
		if a.isHost(g) && a.host != nil {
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
	return markOf(best), agentLook[best].style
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
	for _, st := range stateOrder {
		if c := count[st]; c > 0 {
			look := agentLook[st]
			if st == "blocked" {
				l.pill(look.style, look.mark+sayCount(c), a.g.nerd) // wants you
				l.add("", " ")
				continue
			}
			l.add(look.style, markOf(st)+sayCount(c)+" ")
		}
	}
	if n == 42 && eggsOn() {
		l.add(cFaint, "don't panic ")
	}
	l.right(cFaint, "a", w-1)
	return l.b.String()
}

// agentRows lists every other agent by state, what wants you first, and in
// each state the ones in this tree first.
func (a *app) agentRows() []*agent {
	var out []*agent
	for _, st := range stateOrder {
		var here, rest []*agent
		for _, g := range a.others() {
			if g.shownState() != st {
				continue
			}
			if a.inTree(g.Cwd) {
				here = append(here, g)
			} else {
				rest = append(rest, g)
			}
		}
		out = append(append(out, here...), rest...)
	}
	return out
}

// agentDisplay is the list as it shows: a heading over each state's agents.
// An entry is an index into rows, or -1 for a heading, named in title.
type agentEntry struct {
	row   int
	title string
	state string
}

func agentDisplay(rows []*agent) []agentEntry {
	var out []agentEntry
	last := ""
	for i, g := range rows {
		if st := g.shownState(); st != last {
			out = append(out, agentEntry{row: -1, title: agentLook[st].title, state: st})
			last = st
		}
		out = append(out, agentEntry{row: i})
	}
	return out
}

func (a *app) agentLines(w, body int) []string {
	rows := a.agentRows()
	var out []string
	if len(rows) == 0 {
		var l line
		quiet := " No other agents are running in Rex."
		if lucky(today(), 4) {
			quiet = " " + emptySayings[today()%int64(len(emptySayings))]
		}
		l.add(cMuted, quiet)
		out = append(out, l.b.String())
	}
	if a.ag.cur >= len(rows) {
		a.ag.cur = max(0, len(rows)-1)
	}
	disp := agentDisplay(rows)
	curAt := 0
	for i, e := range disp {
		if e.row == a.ag.cur {
			curAt = i
		}
	}
	start := 0
	if curAt >= body-1 {
		start = curAt - body + 2
	}
	a.ag.start = start
	for i := start; i < len(disp) && len(out) < body-1; i++ {
		e := disp[i]
		if e.row < 0 {
			// Plain headings: bold, in the state's color.
			var h line
			h.add("1;"+strings.TrimPrefix(agentLook[e.state].style, "1;"), " "+e.title)
			out = append(out, h.b.String())
			continue
		}
		g := rows[e.row]
		st := g.shownState()
		look := agentLook[st]
		sel := e.row == a.ag.cur
		l := line{sel: sel}
		l.add(look.style, "  "+markOf(st)+" ")
		where := relTo(a.rootDir, g.Cwd)
		if !a.inTree(g.Cwd) {
			where = shortHome(g.Cwd)
		} else if g.Cwd == a.rootDir {
			where = "."
		}
		tag := g.short() + " · " + where
		// Names are grey: color is for states. Plain when picked or loud.
		nameStyle := cMuted
		if sel || look.loud {
			nameStyle = cText
		}
		l.add(nameStyle, truncate(g.name(), w-l.w-runewidth.StringWidth(tag)-3))
		l.right(cFaint, truncate(tag, w-l.w-2), w-1)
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
		disp := agentDisplay(rows)
		i := a.ag.start + k.y - headLines - 1
		if i >= 0 && i < len(disp) && disp[i].row >= 0 {
			a.ag.cur = disp[i].row
			a.ag.view = false
			a.jump(rows[a.ag.cur])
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
	if t, ok := a.touched[a.rows[a.cur].path]; ok && t.kind == kWrite && time.Since(t.at) < dotFor && eggsOn() {
		// Both of them edited it: a word from Egon.
		l.add(cWrite, " Don't cross the streams: ")
		l.add(cText, truncate(e.who+" edited it too", w-l.w-runewidth.StringWidth(ago)-1))
		l.add(cMuted, ago)
		return l.b.String(), true
	}
	l.add(cOther, " Edited by ")
	l.add(cText, truncate(e.who, w-l.w-runewidth.StringWidth(ago)-1))
	l.add(cMuted, ago)
	return l.b.String(), true
}

func (a *app) otherSelected() bool {
	return a.cur >= 0 && a.cur < len(a.rows) && a.ag.edits[a.rows[a.cur].path].who != ""
}
