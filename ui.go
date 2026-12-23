package main

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

// How long Claude's touches show.
const (
	shimmerFor = 3 * time.Second  // the name shimmers
	tintFor    = time.Minute      // the name keeps the color
	dotFor     = 15 * time.Minute // a dot in the right column
)

type app struct {
	rootDir string
	root    *node
	git     gitState
	gitCh   chan gitState
	gitBusy bool
	gitDue  time.Time

	host        harness // the agent the tree follows, or nil
	claudeBlock string  // the host's pane (named for Claude, the first host)
	hostPID     int     // an agent the tree only closes with
	ag          agentsState
	tails       map[string]*tail
	tailsAt     time.Time
	touched     map[string]event // the last thing Claude did to each path
	lastEv      event
	primed      bool // the transcript's backlog has been read
	follow      bool
	showHidden  bool

	rows      []*node
	cur, off  int
	w, h      int
	help      bool
	filter    bool
	query     string
	index     []string
	matches   []string
	mcur      int
	toast     string
	toastAt   time.Time
	clickAt   time.Time
	clickRow  int
	quit      bool
	quitAsk   time.Time // when q last asked to be pressed again
	needsDraw bool

	g      glyphs
	sizes  map[string]dirSize
	sizing map[string]bool
	sizeCh chan sizeResult

	nvim   *nvimPane // the nvim files open in, in the place of Claude's pane
	nvimN  int
	active string // the file nvim shows
	side   string // "left" or "right" of Claude
	ratio  int    // the tree's share of the space, in percent

	menu       *menuState // the menu, waiting for the palette or drawn here
	menuCh     chan menuResult
	ql         *exec.Cmd // Quick Look, while it shows a file
	qlPath     string
	qlDone     chan *exec.Cmd
	evCh       chan rexEvent // what Rex says about the pane beside the tree
	shellCwd   string        // that pane's folder, when it's a shell
	widenTries int
	sizeAt     time.Time // when the pane last changed size
	share      float64   // the tree's share of the split, once widen changed it
	evCmd      *exec.Cmd
	pollAt     time.Time // poll at the next tick: something changed beside the tree
	adoptAt    time.Time // look for an agent that started in the shell beside it
	adopted    bool      // the host started after the tree, in that shell
	anchorCols int
	hostCwd    string // the host's folder when the tree last looked
	hostMoves  int    // the host's /cd the tree has followed

	keys         []string  // the last keys, for the Konami code
	lastKey      time.Time // when a key was last pressed
	rainUntil    time.Time // the digital rain, while it falls
	rainSeed     int64
	rainbowUntil time.Time
	drawRow      int // the row being drawn, for the rainbow

	out *bufio.Writer
}

func newApp(dir string, host harness, claudeBlock string) *app {
	a := &app{
		rootDir:     dir,
		root:        newRoot(dir),
		gitCh:       make(chan gitState, 1),
		host:        host,
		claudeBlock: claudeBlock,
		tails:       map[string]*tail{},
		touched:     map[string]event{},
		follow:      true,
		showHidden:  true,
		out:         bufio.NewWriterSize(os.Stdout, 64<<10),
		g:           pickGlyphs(),
		sizes:       map[string]dirSize{},
		sizing:      map[string]bool{},
		sizeCh:      make(chan sizeResult, 64),
		ag:          agentsState{ch: make(chan agentScan, 1)},
		menuCh:      make(chan menuResult, 1),
		qlDone:      make(chan *exec.Cmd, 1),
		evCh:        make(chan rexEvent, 64),
	}
	a.git.top = gitTop(dir)
	return a
}

func (a *app) run() error {
	defer a.closeNvim()
	defer a.closeQuickLook()
	defer a.stopEvents()
	fd := int(os.Stdin.Fd())
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer term.Restore(fd, old)
	a.out.WriteString("\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1006h\x1b]2;files\x07")
	a.out.Flush()
	defer func() {
		a.out.WriteString("\x1b[?1000l\x1b[?1006l\x1b[?25h\x1b[?1049l")
		a.out.Flush()
	}()

	input := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				close(input)
				return
			}
			input <- append([]byte(nil), buf[:n]...)
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)

	a.poll()
	a.startGit()
	a.watchEvents()
	if day := dayLine(time.Now()); day != "" {
		a.say(day) // some days have their own line
	}
	a.needsDraw = true
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	lastPoll := time.Now()
	for !a.quit {
		select {
		case b, ok := <-input:
			if !ok {
				return nil
			}
			for _, k := range parseKeys(b) {
				a.key(k)
			}
			a.needsDraw = true
		case r := <-a.sizeCh:
			a.sizes[r.path] = dirSize{size: r.size, at: time.Now()}
			delete(a.sizing, r.path)
			a.needsDraw = true
		case s := <-a.ag.ch:
			a.gotAgents(s)
		case g := <-a.gitCh:
			if g.top != a.git.top {
				break // from before the tree followed a cd to another repo
			}
			a.git, a.gitBusy = g, false
			a.needsDraw = true
		case r := <-a.menuCh:
			a.gotMenu(r)
			a.needsDraw = true
		case c := <-a.qlDone:
			if a.ql == c {
				a.ql, a.qlPath = nil, ""
			}
		case ev := <-a.evCh:
			a.gotEvent(ev)
		case <-sig:
			return nil
		case now := <-tick.C:
			a.maybeRain(now)
			if !a.rainUntil.IsZero() && now.After(a.rainUntil) {
				a.rainUntil = time.Time{}
				a.needsDraw = true
			}
			if !a.adoptAt.IsZero() && now.After(a.adoptAt) {
				a.adopt()
				a.needsDraw = true
			}
			if now.Sub(lastPoll) >= 700*time.Millisecond || !a.pollAt.IsZero() {
				lastPoll, a.pollAt = now, time.Time{}
				a.poll()
				if now.After(a.gitDue) {
					a.startGit()
				}
			}
			if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil && (w != a.w || h != a.h) {
				a.w, a.h = w, h
				a.needsDraw = true
				a.sizeAt = now
			}
			if !a.sizeAt.IsZero() && now.Sub(a.sizeAt) > 400*time.Millisecond {
				a.sizeAt = time.Time{}
				a.widen() // once the size has settled
			}
			if a.needsDraw || a.animating() {
				a.draw()
				a.needsDraw = false
			}
		}
	}
	return nil
}

// poll follows Claude (its session, transcripts and process) and the files.
func (a *app) poll() {
	if a.host != nil {
		if !alive(a.host.pid()) {
			if a.adopted {
				a.dropHost()
			} else {
				a.quit = true
				return
			}
		}
	}
	if a.host != nil {
		if a.host.update() {
			a.tails = map[string]*tail{} // /clear or /resume: a new transcript
			a.tailsAt = time.Time{}
		}
	}
	if a.hostPID > 0 && !alive(a.hostPID) {
		a.quit = true
		return
	}
	a.pollAgents()
	a.followLogs()
	for p, t := range a.tails {
		if t.gone {
			delete(a.tails, p)
			a.tailsAt = time.Time{} // look for where it went now
		}
	}
	if a.host != nil && time.Since(a.tailsAt) > 5*time.Second {
		a.tailsAt = time.Now()
		for _, p := range a.host.transcripts() {
			if a.tails[p] == nil {
				a.tails[p] = &tail{path: p}
			}
		}
	}
	for _, t := range a.tails {
		for _, line := range t.lines() {
			for _, ev := range a.host.events(line) {
				a.record(ev)
			}
		}
	}
	a.primed = true
	a.followHost()
	a.followNvim()
	if a.root.refresh() {
		a.needsDraw = true
	}
	// Edits don't change a folder's time, so check the files that show.
	for i := a.off; i < len(a.rows) && i < a.off+a.bodyHeight(); i++ {
		if n := a.rows[i]; !n.dir {
			if st, err := os.Stat(n.path); err == nil && st.Size() != n.size {
				n.size = st.Size()
				a.needsDraw = true
			}
		}
	}
}

// record notes something Claude did, and opens folders to show it.
func (a *app) record(ev event) {
	if relTo(a.rootDir, ev.path) == ev.path && ev.path != a.rootDir {
		return // outside the tree
	}
	st, err := os.Stat(ev.path)
	if err != nil {
		return
	}
	if ev.kind == kSearch && !st.IsDir() {
		ev.kind = kRead
	}
	// Live is what happened since the tree opened; the backlog only tints.
	if a.primed && time.Since(ev.at) < 30*time.Second {
		ev.at = time.Now() // shimmer from when it shows, not when it was logged
		if a.follow && ev.path != a.rootDir {
			if n := a.root.find(ev.path, true); n != nil && n.dir && ev.kind != kSearch {
				n.open = true
			}
		}
		if ev.kind == kWrite {
			a.gitDue = time.Now().Add(300 * time.Millisecond)
		}
	}
	if old, ok := a.touched[ev.path]; ok && old.kind == kWrite && ev.kind != kWrite && ev.at.Sub(old.at) < tintFor {
		ev.kind = kWrite // a read right after a write stays a write
	}
	a.touched[ev.path] = ev
	if ev.at.After(a.lastEv.at) {
		a.lastEv = ev
	}
	a.needsDraw = true
}

func (a *app) startGit() {
	if a.gitBusy || a.git.top == "" {
		return
	}
	a.gitBusy = true
	a.gitDue = time.Now().Add(3 * time.Second)
	top := a.git.top
	go func() { a.gitCh <- readGit(top) }()
}

func (a *app) animating() bool {
	return time.Since(a.lastEv.at) < shimmerFor+100*time.Millisecond || a.ag.moving ||
		!a.rainUntil.IsZero() || time.Now().Before(a.rainbowUntil) ||
		(a.toast != "" && time.Since(a.toastAt) < 3*time.Second)
}

// --- Drawing ---

// headLines is the rows above the tree: the repo, the branch, a gap, the
// search row and the column headers.
const headLines = 5

// line builds one screen line of styled text.
type line struct {
	b   strings.Builder
	w   int
	sel bool
}

func (l *line) add(style, s string) {
	if s == "" {
		return
	}
	sgr := "0"
	if style != "" {
		sgr += ";" + style
	}
	if l.sel {
		sgr += ";" + cSelectBg
	}
	l.b.WriteString("\x1b[" + sgr + "m")
	l.b.WriteString(s)
	l.w += runewidth.StringWidth(s)
}

func (l *line) pad(to int) {
	if l.w < to {
		l.add("", strings.Repeat(" ", to-l.w))
	}
}

// right pads to put s flush with the right edge at w.
func (l *line) right(style, s string, w int) {
	l.pad(w - runewidth.StringWidth(s))
	l.add(style, s)
}

func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= w {
		return s
	}
	return runewidth.Truncate(s, w, "…")
}

func (a *app) bodyHeight() int { return max(1, a.h-headLines-1) }

func (a *app) draw() {
	w, h := a.w, a.h
	if w < 12 || h < headLines+2 {
		return
	}
	if !a.rainUntil.IsZero() {
		a.paint(a.rainLines())
		return
	}
	a.rows = a.root.rows(a.showHidden, a.rows[:0])
	if a.cur >= len(a.rows) {
		a.cur = len(a.rows) - 1
	}
	if a.cur < 0 {
		a.cur = 0
	}
	body := a.bodyHeight()
	if a.cur < a.off {
		a.off = a.cur
	}
	if a.cur >= a.off+body {
		a.off = a.cur - body + 1
	}
	if a.off > len(a.rows)-body {
		a.off = max(0, len(a.rows)-body)
	}

	lines := a.header(w)
	switch {
	case a.help:
		lines = append(lines, a.helpLines(w, body)...)
	case a.menu != nil && a.menu.shown:
		lines = append(lines, a.menuLines(w, body)...)
	case a.filter:
		lines = append(lines, a.filterLines(w, body)...)
	case a.ag.view:
		lines = append(lines, a.agentLines(w, body)...)
	default:
		now := time.Now()
		live := a.liveDirs(now)
		for i := 0; i < body; i++ {
			if a.off+i >= len(a.rows) {
				lines = append(lines, "")
				continue
			}
			a.drawRow = i
			lines = append(lines, a.row(a.rows[a.off+i], a.off+i == a.cur, w, now, live))
		}
	}
	lines = append(lines, a.footer(w))
	a.paint(lines)
}

// paint puts lines on the screen, all at once.
func (a *app) paint(lines []string) {
	a.out.WriteString("\x1b[?2026h\x1b[H")
	for i, l := range lines {
		a.out.WriteString(l)
		a.out.WriteString("\x1b[0m\x1b[K")
		if i < len(lines)-1 {
			a.out.WriteString("\r\n")
		}
	}
	a.out.WriteString("\x1b[?2026l")
	a.out.Flush()
}

// Header buttons, right to left from the edge: reload, collapse, dotfiles.
func (a *app) buttons() []string {
	return []string{a.g.hidden, a.g.collapse, a.g.reload}
}

func (a *app) header(w int) []string {
	g := a.g
	// The repo, and the buttons.
	var l1 line
	l1.add(cAccent, " "+g.repo+" ")
	btns := strings.Join(a.buttons(), "  ")
	l1.add(cAccentB, truncate(a.root.name, w-l1.w-runewidth.StringWidth(btns)-3))
	hiddenStyle := cMuted
	if a.showHidden {
		hiddenStyle = cAccent
	}
	l1.pad(w - runewidth.StringWidth(btns) - 1)
	for i, b := range a.buttons() {
		if i > 0 {
			l1.add("", "  ")
		}
		st := cMuted
		if i == 0 {
			st = hiddenStyle
		}
		l1.add(st, b)
	}

	// The branch, and what's changed.
	var l2 line
	if a.git.ok {
		br := a.git.branch
		if a.git.ahead > 0 {
			br += " ↑" + strconv.Itoa(a.git.ahead)
		}
		if a.git.behind > 0 {
			br += " ↓" + strconv.Itoa(a.git.behind)
		}
		state, stStyle := g.clean+" no changes", cMuted
		if a.git.changed > 0 {
			state, stStyle = fmt.Sprintf("%s %d changed", g.dirty, a.git.changed), statusColor['M']
		}
		l2.add(cBranch, " "+g.branch+" ")
		l2.add(cBranch, truncate(br, w-l2.w-runewidth.StringWidth(state)-3))
		l2.right(stStyle, state, w-1)
	} else if a.git.top == "" {
		l2.add(cFaint, " not a git repo")
	}

	// The search row.
	var l4 line
	l4.add(cMuted, " "+g.search+" ")
	if a.filter {
		l4.add(cText, truncate(a.query, w-l4.w-8))
		l4.add("7", " ")
		l4.right(cMuted, strconv.Itoa(len(a.matches)), w-1)
	} else {
		l4.add(cFaint, "search files")
		l4.right(cFaint, "/", w-1)
	}

	// The column headers.
	var l5 line
	l5.add(cMuted, "   Name")
	l5.right(cMuted, "Size", w-1)
	return []string{l1.b.String(), l2.b.String(), a.agentsLine(w), l4.b.String(), l5.b.String()}
}

// liveDirs are folders holding something Claude touched a moment ago, so a
// closed folder shows that something in it is happening.
func (a *app) liveDirs(now time.Time) map[string]kind {
	m := map[string]kind{}
	for p, ev := range a.touched {
		if now.Sub(ev.at) > tintFor {
			continue
		}
		for d := filepath.Dir(p); len(d) > len(a.rootDir); d = filepath.Dir(d) {
			if m[d] < ev.kind {
				m[d] = ev.kind
			}
		}
	}
	return m
}

// sizeW is the size column's width; with the dot and git status it makes
// the right-hand columns.
const sizeW = 8

func (a *app) row(n *node, sel bool, w int, now time.Time, live map[string]kind) string {
	l := line{sel: sel}
	l.add("", " "+strings.Repeat("  ", n.depth))
	if n.dir {
		g := a.g.closed
		if n.open {
			g = a.g.open
		}
		l.add(cMuted, g+" ")
	} else {
		l.add("", "  ")
	}

	status := a.git.of(n.path, n.dir)
	ignored := a.git.ok && a.git.isIgnored(n.path, n.dir)
	style, iconStyle := cText, cMuted
	switch {
	case ignored:
		style, iconStyle = cFaint, cFaint
	case n.dir:
		style, iconStyle = cAccentB, cAccent
		if n.hidden() {
			style = cAccent
		}
	case status != 0:
		style = statusColor[status]
	case n.hidden():
		style = cMuted
	}
	if ic, color := a.g.icon(n); ic != "" {
		switch {
		case color == "" || ignored:
		case n.hidden():
			iconStyle = color + ";2" // dim, like the name
		default:
			iconStyle = color
		}
		l.add(iconStyle, ic+" ")
	}

	name := n.name
	if n.link {
		name += " →"
	}
	right := 4 + sizeW + 1
	mark, markStyle := a.badge(n)
	if mark != "" {
		right += 2
	}
	name = truncate(name, w-l.w-right)

	ev, touched := a.touched[n.path]
	if !touched && n.dir && !n.open {
		if k, ok := live[n.path]; ok {
			ev, touched = event{kind: k, at: a.lastEv.at}, true
		}
	}
	age := now.Sub(ev.at)
	base, hi := cRead, cReadHi
	if ev.kind == kWrite {
		base, hi = cWrite, cWriteHi
	}
	switch {
	case touched && age < shimmerFor:
		// A bright band sweeps along the name.
		runes := []rune(name)
		pos := int(age.Seconds()*24)%(len(runes)+6) - 3
		for i, r := range runes {
			st := base
			if i >= pos-1 && i <= pos+1 {
				st = hi
			}
			l.add(st, string(r))
		}
	case touched && age < tintFor:
		l.add(base, name)
	case n.path == a.active:
		l.add(strings.TrimPrefix(style+";1;4", ";"), name) // the file nvim shows
	case time.Now().Before(a.rainbowUntil) && !n.dir:
		l.add(a.rainbowStyle(a.drawRow), name)
	default:
		l.add(style, name)
	}

	if mark != "" {
		l.add(markStyle, " "+mark)
	}
	l.pad(w - 4 - sizeW - 1)
	dot, dotStyle := " ", ""
	if e, ok := a.ag.edits[n.path]; ok {
		dot, dotStyle = "◇", cOther // another agent edited it
		if now.Sub(e.at) > tintFor {
			dotStyle += ";2"
		}
	}
	if t, ok := a.touched[n.path]; ok && now.Sub(t.at) < dotFor {
		dot, dotStyle = "•", cRead
		if t.kind == kWrite {
			dotStyle = cWrite
		}
		if t.kind == kSearch {
			dot = "◦"
		}
		if now.Sub(t.at) > tintFor {
			dotStyle += ";2"
		}
	}
	l.add(dotStyle, dot)
	l.add("", " ")
	st, stStyle := " ", ""
	switch {
	case n.dir && status == 0 && a.git.dirty[n.path]:
		st, stStyle = "•", statusColor['M']
	case status != 0:
		st, stStyle = string(status), statusColor[status]
	}
	l.add(stStyle, st)
	size := ""
	if n.dir {
		if sz, ok := a.dirSize(n.path); ok {
			size = humanSize(sz)
		}
	} else if n.size >= 0 {
		size = humanSize(n.size)
	}
	l.right(cMuted, size, w-1)
	l.pad(w)
	return l.b.String()
}

func (a *app) footer(w int) string {
	var l line
	switch {
	case a.menu != nil && !a.menu.shown:
		l.add(cMuted, " "+truncate("Choose in the command palette · esc", w-2))
	case a.toast != "" && time.Since(a.toastAt) < 3*time.Second:
		l.add(statusColor['A'], " "+truncate(a.toast, w-2))
	case !a.ag.view && !a.filter && !a.help && a.otherSelected():
		s, _ := a.otherFooter(w)
		return s
	case a.lastEv.path != "" && time.Since(a.lastEv.at) < 10*time.Minute:
		verb, st := "Read", cRead
		switch a.lastEv.kind {
		case kWrite:
			verb, st = "Edited", cWrite
		case kSearch:
			verb = "Searched"
		}
		ago := " · " + shortAge(time.Since(a.lastEv.at))
		rel := relTo(a.rootDir, a.lastEv.path)
		l.add(st, " "+verb+" ")
		l.add(cText, truncate(rel, w-l.w-runewidth.StringWidth(ago)-1))
		l.add(cMuted, ago)
	case a.help && eggsOn():
		l.add(cFaint, truncate(" There are a few secrets in here. ↑↑↓↓…", w))
	default:
		hint := " ?: shortcuts"
		if a.host == nil {
			hint += " · no agent session"
		}
		l.add(cMuted, truncate(hint, w))
	}
	return l.b.String()
}

func shortAge(d time.Duration) string {
	switch {
	case d < 5*time.Second:
		return "now"
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	default:
		return strconv.Itoa(int(d.Minutes())) + "m"
	}
}

var helpText = [][2]string{
	{"↑↓ j k", "move"},
	{"→ l  ← h", "open or close a folder"},
	{"enter", "open in Claude's place"},
	{"esc esc", "in nvim: bring Claude back"},
	{"b", "switch between Claude and nvim"},
	{"m", "move the tree to Claude's other side"},
	{"d", "diff against HEAD, in nvim"},
	{"e", "edit in $EDITOR"},
	{"x", "menu: open with, Quick Look, paths"},
	{"", "  right-click does it too"},
	{"space", "preview: text floats, the rest in Quick Look"},
	{"o", "open in the default app"},
	{"@", "mention in Claude's prompt"},
	{"i", "type the path at the prompt beside"},
	{"a", "agents: go to one, or mark it read"},
	{"y  Y", "copy the relative or full path"},
	{"/", "find a file"},
	{".", "show or hide dotfiles"},
	{"f", "follow Claude: open folders it works in"},
	{"c", "close every folder"},
	{"r", "reload"},
	{"q", "quit (twice while a file has Claude's place)"},
	{"", ""},
	{"", "Claude's • reads cyan, edits yellow"},
	{"", "M modified · ? new · • changes inside"},
	{"", "◆ needs you ✖ trouble ◐ working ● done ○ idle"},
	{"", "◇ a file another agent edited"},
}

func (a *app) helpLines(w, body int) []string {
	var out []string
	for _, kv := range helpText {
		var l line
		l.add(cAccentB, " "+runewidth.FillRight(kv[0], 10))
		l.add("", truncate(strings.ReplaceAll(kv[1], "Claude", a.hostName()), w-12))
		out = append(out, l.b.String())
	}
	for len(out) < body {
		out = append(out, "")
	}
	return out[:body]
}

// --- Finding files ---

func (a *app) startFilter() {
	a.filter, a.query, a.mcur = true, "", 0
	a.index = a.index[:0]
	if a.git.top != "" {
		out, err := exec.Command("git", "-C", a.rootDir, "ls-files", "-co", "--exclude-standard", "-z").Output()
		if err == nil {
			for _, p := range strings.Split(string(out), "\x00") {
				if p != "" {
					a.index = append(a.index, filepath.Join(a.rootDir, p))
				}
			}
		}
	}
	if len(a.index) == 0 {
		filepath.WalkDir(a.rootDir, func(p string, d os.DirEntry, err error) error {
			if err != nil || len(a.index) > 50000 {
				return filepath.SkipDir
			}
			if d.IsDir() && (skipNames[d.Name()] || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			if !d.IsDir() {
				a.index = append(a.index, p)
			}
			return nil
		})
	}
	a.match()
}

func (a *app) match() {
	a.matches = a.matches[:0]
	words := strings.Fields(strings.ToLower(a.query))
	for _, p := range a.index {
		rel := strings.ToLower(relTo(a.rootDir, p))
		ok := true
		for _, wd := range words {
			if !strings.Contains(rel, wd) {
				ok = false
				break
			}
		}
		if ok {
			a.matches = append(a.matches, p)
		}
	}
	if len(words) > 0 {
		last := words[len(words)-1]
		sort.SliceStable(a.matches, func(i, j int) bool {
			bi := strings.Contains(strings.ToLower(filepath.Base(a.matches[i])), last)
			bj := strings.Contains(strings.ToLower(filepath.Base(a.matches[j])), last)
			if bi != bj {
				return bi
			}
			return len(a.matches[i]) < len(a.matches[j])
		})
	}
	if a.mcur >= len(a.matches) {
		a.mcur = max(0, len(a.matches)-1)
	}
}

func (a *app) filterLines(w, body int) []string {
	var out []string
	start := 0
	if a.mcur >= body {
		start = a.mcur - body + 1
	}
	for i := start; i < len(a.matches) && len(out) < body; i++ {
		rel := relTo(a.rootDir, a.matches[i])
		l := line{sel: i == a.mcur}
		dir, base := filepath.Split(rel)
		l.add("", " ")
		if dw := w - 2 - runewidth.StringWidth(base); dw > 0 {
			l.add(cMuted, truncate(dir, dw))
		}
		l.add("", truncate(base, w-l.w-1))
		l.pad(w)
		out = append(out, l.b.String())
	}
	for len(out) < body {
		out = append(out, "")
	}
	return out
}

// --- Keys and mouse ---

type key struct {
	name string // "up", "enter", "esc", a character, "click", "wheelup", ...
	x, y int
}

func parseKeys(b []byte) []key {
	var keys []key
	for i := 0; i < len(b); {
		c := b[i]
		if c == 0x1b {
			rest := b[i+1:]
			switch {
			case len(rest) == 0:
				keys = append(keys, key{name: "esc"})
				i++
				continue
			case len(rest) >= 2 && rest[0] == '[' && rest[1] == '<':
				end := 2
				for end < len(rest) && rest[end] != 'M' && rest[end] != 'm' {
					end++
				}
				if end < len(rest) {
					p := strings.Split(string(rest[2:end]), ";")
					if len(p) == 3 {
						btn, _ := strconv.Atoi(p[0])
						x, _ := strconv.Atoi(p[1])
						y, _ := strconv.Atoi(p[2])
						switch {
						case btn == 64:
							keys = append(keys, key{name: "wheelup"})
						case btn == 65:
							keys = append(keys, key{name: "wheeldown"})
						case btn == 0 && rest[end] == 'M':
							keys = append(keys, key{name: "click", x: x, y: y})
						case btn == 2 && rest[end] == 'M':
							keys = append(keys, key{name: "rclick", x: x, y: y})
						}
					}
				}
				i += 2 + end
				continue
			case len(rest) >= 2 && (rest[0] == '[' || rest[0] == 'O'):
				end := 1
				for end < len(rest) && (rest[end] < 0x40 || rest[end] > 0x7e) {
					end++
				}
				if end >= len(rest) {
					i = len(b)
					continue
				}
				seq := string(rest[1 : end+1])
				names := map[string]string{"A": "up", "B": "down", "C": "right", "D": "left",
					"H": "home", "F": "end", "1~": "home", "4~": "end", "5~": "pgup", "6~": "pgdn"}
				if n, ok := names[seq]; ok {
					keys = append(keys, key{name: n})
				}
				i += 2 + end
				continue
			default:
				keys = append(keys, key{name: "esc"})
				i++
				continue
			}
		}
		switch c {
		case '\r', '\n':
			keys = append(keys, key{name: "enter"})
		case 0x7f, 0x08:
			keys = append(keys, key{name: "backspace"})
		case 0x03:
			keys = append(keys, key{name: "ctrl-c"})
		case 0x04:
			keys = append(keys, key{name: "pgdn"})
		case 0x15:
			keys = append(keys, key{name: "pgup"})
		case 0x0e:
			keys = append(keys, key{name: "down"})
		case 0x10:
			keys = append(keys, key{name: "up"})
		case '\t':
			keys = append(keys, key{name: "tab"})
		default:
			r, size := utf8.DecodeRune(b[i:])
			if c >= 0x20 && r != utf8.RuneError {
				keys = append(keys, key{name: string(r)})
			}
			i += size
			continue
		}
		i++
	}
	return keys
}

func (a *app) key(k key) {
	if k.name == "ctrl-c" {
		a.quit = true
		return
	}
	a.lastKey = time.Now()
	if !a.rainUntil.IsZero() {
		a.rainUntil = time.Time{} // a key stops the rain
		return
	}
	if a.menu == nil && !a.filter {
		if done, swallow := a.heard(k.name); done {
			a.rain(3 * time.Second) // a little rain, then the rainbow
			a.rainbowUntil = time.Now().Add(33 * time.Second)
			a.say("↑↑↓↓←→←→BA · thirty lives, and a rainbow")
			a.toastAt = a.rainUntil // it shows when the rain stops
			return
		} else if swallow {
			return
		}
	}
	if a.menu != nil {
		a.menuKey(k)
		return
	}
	if a.filter {
		a.filterKey(k)
		return
	}
	if a.ag.view {
		if k.name == "click" && k.y <= headLines {
			a.ag.view = false
		} else {
			a.agentKey(k)
			return
		}
	}
	if a.help {
		a.help = false
		if k.name == "?" || k.name == "esc" || k.name == "q" {
			return
		}
	}
	var n *node
	if a.cur >= 0 && a.cur < len(a.rows) {
		n = a.rows[a.cur]
	}
	page := a.bodyHeight()
	if k.name != "q" {
		a.quitAsk = time.Time{}
	}
	switch k.name {
	case "q":
		a.pressQ()
	case "up", "k":
		a.cur--
	case "down", "j":
		a.cur++
	case "home", "g":
		a.cur = 0
	case "end", "G":
		a.cur = len(a.rows) - 1
	case "pgup":
		a.cur -= page
	case "pgdn":
		a.cur += page
	case "wheelup":
		a.cur -= 3
	case "wheeldown":
		a.cur += 3
	case "right", "l":
		if n != nil && n.dir {
			if n.open {
				a.cur++
			} else {
				n.open = true
			}
		} else if n != nil && k.name == "l" {
			a.openFile(n, false)
		}
	case "left", "h":
		if n == nil {
			break
		}
		if n.dir && n.open {
			n.open = false
		} else if n.parent != nil && n.parent != a.root {
			a.selectNode(n.parent)
			n.parent.open = false
		}
	case "enter", " ":
		if n == nil {
			break
		}
		if n.dir {
			n.open = !n.open
		} else if k.name == "enter" {
			a.openFile(n, false)
		} else {
			a.preview(n.path)
		}
	case "e":
		if n != nil && !n.dir {
			a.openFile(n, true)
		}
	case "o":
		if n != nil {
			a.openDefault(n.path)
		}
	case "@":
		if n != nil {
			a.mention(n.path)
		}
	case "i":
		if n != nil {
			a.insertPath(n.path)
		}
	case "x":
		a.openMenu()
	case "rclick":
		if i := a.off + k.y - headLines - 1; k.y > headLines && i < len(a.rows) && !a.filter && !a.help {
			a.cur = i
			a.openMenu()
		}
	case "y", "Y":
		if n != nil {
			p := n.path
			if k.name == "y" {
				p = relTo(a.rootDir, p)
			}
			a.copy(p)
		}
	case "/":
		a.startFilter()
	case ".":
		a.showHidden = !a.showHidden
		a.say(map[bool]string{true: "Showing dotfiles", false: "Hiding dotfiles"}[a.showHidden])
	case "f":
		a.follow = !a.follow
		a.say(map[bool]string{true: "Following ", false: "Not following "}[a.follow] + a.hostName())
	case "b":
		a.toggleEditor()
	case "m":
		a.moveSide()
	case "d":
		a.diff(n)
	case "c":
		a.root.collapseAll()
		a.cur = 0
	case "r":
		a.root.load()
		a.startGit()
		a.say("Reloaded")
	case "a":
		a.openAgents()
	case "?":
		a.help = true
	case "click":
		a.click(k)
	}
}

// click handles a left click: a header button, the search row, or a row.
func (a *app) click(k key) {
	switch {
	case k.y == 1:
		// The buttons sit at the right edge, two columns apart.
		x := a.w - 1
		btns := a.buttons()
		for i := len(btns) - 1; i >= 0; i-- {
			bw := runewidth.StringWidth(btns[i])
			if k.x > x-bw-1 && k.x <= x+1 {
				switch i {
				case 0:
					a.key(key{name: "."})
				case 1:
					a.key(key{name: "c"})
				case 2:
					a.key(key{name: "r"})
				}
				return
			}
			x -= bw + 2
		}
		return
	case k.y == 3:
		a.openAgents()
		return
	case k.y == 4:
		if !a.filter {
			a.startFilter()
		}
		return
	case k.y <= headLines:
		return
	}
	if a.filter {
		i := k.y - headLines - 1
		if i >= 0 && i < len(a.matches) {
			a.mcur = i
			a.filterKey(key{name: "enter"})
		}
		return
	}
	i := a.off + k.y - headLines - 1
	if i < 0 || i >= len(a.rows) {
		return
	}
	double := i == a.clickRow && time.Since(a.clickAt) < 400*time.Millisecond
	a.cur, a.clickRow, a.clickAt = i, i, time.Now()
	if n := a.rows[i]; n.dir {
		n.open = !n.open
	} else if double {
		a.openFile(n, false)
	}
}

func (a *app) filterKey(k key) {
	switch k.name {
	case "esc":
		a.filter = false
	case "enter":
		if a.mcur < len(a.matches) {
			if n := a.root.find(a.matches[a.mcur], true); n != nil {
				a.rows = a.root.rows(a.showHidden, a.rows[:0])
				a.selectNode(n)
			}
		}
		a.filter = false
	case "up":
		a.mcur = max(0, a.mcur-1)
	case "down", "tab":
		a.mcur = min(len(a.matches)-1, a.mcur+1)
	case "backspace":
		if r := []rune(a.query); len(r) > 0 {
			a.query = string(r[:len(r)-1])
			a.match()
		}
	default:
		if len([]rune(k.name)) == 1 {
			a.query += k.name
			a.mcur = 0
			a.match()
		}
	}
}

func (a *app) selectNode(n *node) {
	a.rows = a.root.rows(a.showHidden, a.rows[:0])
	for i, r := range a.rows {
		if r == n {
			a.cur = i
			return
		}
	}
}

func (a *app) say(s string) { a.toast, a.toastAt = s, time.Now() }

// --- Opening files ---

var markdownExt = map[string]bool{".md": true, ".markdown": true, ".dok": true}

// binaryExt are files an editor can't show; they go to the default app.
var binaryExt = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".heic": true, ".ico": true,
	".pdf": true, ".mp4": true, ".mov": true, ".mp3": true, ".wav": true, ".zip": true, ".gz": true,
	".docx": true, ".xlsx": true, ".pptx": true, ".woff": true, ".woff2": true, ".ttf": true,
}

func (a *app) openFile(n *node, edit bool) {
	ext := strings.ToLower(filepath.Ext(n.path))
	if !edit && binaryExt[ext] {
		a.openDefault(n.path)
		return
	}
	pane := a.swapPane()
	if !edit && markdownExt[ext] {
		if rdxt, err := exec.LookPath("rdxt"); err == nil {
			if pane != "" {
				out, err := exec.Command(rdxt, "open", "--in-place-of", pane, n.path).CombinedOutput()
				if err == nil {
					return
				}
				if !strings.Contains(string(out), "in-place-of") { // an rdxt from before --in-place-of floats
					a.say("rdxt: " + strings.TrimSpace(string(out)))
					return
				}
			}
			if out, err := exec.Command(rdxt, "open", "--float", n.path).CombinedOutput(); err != nil {
				a.say("rdxt: " + strings.TrimSpace(string(out)))
			}
			return
		}
	}
	ed := editor()
	var err error
	switch {
	case pane != "" && isNvim(ed):
		err = a.openNvim(ed, pane, n.path, "")
	case pane != "":
		_, err = openInPlaceOf(pane, append(ed, n.path), filepath.Dir(n.path), n.name)
	default:
		err = float(os.Getenv("REX_BLOCK"), append(ed, n.path), filepath.Dir(n.path), n.name)
	}
	if err != nil {
		a.say(err.Error())
	}
}

// pressQ quits, but while a document has Claude's place it asks for a second
// q first: a q meant for nvim or rdxt beside the tree shouldn't close it.
func (a *app) pressQ() {
	if !a.quitAsk.IsZero() && time.Since(a.quitAsk) < 3*time.Second {
		a.quit = true
		return
	}
	if !a.standingIn() {
		a.quit = true
		return
	}
	a.quitAsk = time.Now()
	a.say("Press q again to close the tree")
}

// standingIn says whether something has Claude's place in the window: nvim,
// rdxt or an editor the tree opened there.
func (a *app) standingIn() bool {
	if a.claudeBlock == "" {
		return false
	}
	return placement(a.claudeBlock) == "detached"
}

// swapPane is the pane a file opens in the place of: Claude's, or the nvim
// that stands in for it. "" means a floating window, as with REXTREE_OPEN=float
// or with no Claude pane to stand in for.
func (a *app) swapPane() string {
	if os.Getenv("REXTREE_OPEN") == "float" || a.claudeBlock == "" {
		return ""
	}
	if placement(a.claudeBlock) == "placed" {
		return a.claudeBlock
	}
	if a.nvim != nil && placement(a.nvim.block) == "placed" {
		return a.nvim.block // nvim has Claude's place; quitting what opens there brings nvim back
	}
	return ""
}

// editor is $VISUAL, then $EDITOR, then vi.
func editor() []string {
	for _, v := range []string{"VISUAL", "EDITOR"} {
		if e := strings.Fields(os.Getenv(v)); len(e) > 0 {
			return e
		}
	}
	return []string{"vi"}
}

// openDefault opens a file in its default app: open on a Mac, the Windows
// app from WSL, xdg-open elsewhere on Linux.
func (a *app) openDefault(p string) {
	var cmd *exec.Cmd
	switch {
	case runtime.GOOS == "darwin":
		cmd = exec.Command("open", p)
	case isWSL():
		if wv, err := exec.LookPath("wslview"); err == nil {
			cmd = exec.Command(wv, p)
		} else if win, err := exec.Command("wslpath", "-w", p).Output(); err == nil {
			cmd = exec.Command("explorer.exe", strings.TrimSpace(string(win)))
		}
	default:
		cmd = exec.Command("xdg-open", p)
	}
	if cmd == nil || cmd.Start() != nil {
		a.say("Couldn't open " + filepath.Base(p))
		return
	}
	go cmd.Wait()
	a.say("Opened " + filepath.Base(p))
}

// mention types @path into Claude's prompt and moves the focus there.
func (a *app) mention(p string) {
	if a.claudeBlock == "" {
		a.copy(p)
		return
	}
	if a.host == nil {
		a.insertPath(p) // a shell beside the tree has no @
		return
	}
	dir := ""
	if a.host != nil {
		dir = a.host.cwd()
	}
	if dir == "" {
		dir = a.rootDir
	}
	rel := relTo(dir, p)
	if strings.ContainsAny(rel, " \t") {
		rel = `"` + rel + `"`
	}
	if _, err := rex("send", "-b", a.claudeBlock, "@"+rel+" "); err != nil {
		a.say(err.Error())
		return
	}
	rex("focus", a.claudeBlock)
	a.say("Sent @" + rel + " to " + a.hostName())
}

// copy puts text on the clipboard with OSC 52, which Rex passes on.
func (a *app) copy(s string) {
	a.out.WriteString("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(s)) + "\x07")
	a.out.Flush()
	a.say("Copied " + s)
}

// hostName is the agent's name for people, Claude when there's none.
func (a *app) hostName() string {
	if a.host != nil {
		return a.host.name()
	}
	return "Claude"
}
