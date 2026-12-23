package main

// Events: the tree follows what Rex says about the pane beside it with
// `rex events`, instead of asking every so often. It closes the moment that
// pane closes. Beside a shell it follows the shell's cd, and it takes up a
// Claude Code or Codex that starts in that shell.

import (
	"bufio"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// rexEvent is one thing Rex says happened to the pane beside the tree.
type rexEvent struct {
	kind string // closed, exited, process, pwd, size
	pwd  string
	cols int
}

// watchEvents runs `rex events` for the session that holds the pane beside
// the tree, and passes that pane's events to the main loop. It starts again
// if rex stops, until the tree quits.
func (a *app) watchEvents() {
	anchor := a.claudeBlock
	if anchor == "" || os.Getenv("REXTREE_EVENTS") == "0" {
		return
	}
	go func() {
		for !a.quit {
			cmd := exec.Command(rexBin(), "events", "-s", anchor, "--json")
			out, err := cmd.StdoutPipe()
			if err != nil || cmd.Start() != nil {
				return
			}
			a.evCmd = cmd
			sc := bufio.NewScanner(out)
			sc.Buffer(make([]byte, 64<<10), 16<<20) // a clipboard copy can be large
			for sc.Scan() {
				if ev, ok := parseEvent(sc.Bytes(), anchor); ok {
					a.evCh <- ev
				}
			}
			cmd.Wait()
			time.Sleep(3 * time.Second)
		}
	}()
}

func (a *app) stopEvents() {
	if a.evCmd != nil && a.evCmd.Process != nil {
		a.evCmd.Process.Kill()
	}
}

// parseEvent picks out the events of block from one line of `rex events --json`.
func parseEvent(b []byte, block string) (rexEvent, bool) {
	var v struct {
		Payload struct {
			Event struct {
				Type    string `json:"type"`
				Payload struct {
					BlockID string `json:"block_id"`
					Name    string `json:"name"`
					Payload struct {
						Pwd     string `json:"pwd"`
						Columns int    `json:"columns"`
					} `json:"payload"`
				} `json:"payload"`
			} `json:"event"`
		} `json:"payload"`
	}
	if json.Unmarshal(b, &v) != nil {
		return rexEvent{}, false
	}
	e := v.Payload.Event
	if e.Payload.BlockID != block {
		return rexEvent{}, false
	}
	switch {
	case e.Type == "block_closed":
		return rexEvent{kind: "closed"}, true
	case e.Type != "block_event":
		return rexEvent{}, false
	}
	switch e.Payload.Name {
	case "child_exited":
		return rexEvent{kind: "exited"}, true
	case "process_changed":
		return rexEvent{kind: "process"}, true
	case "pwd_changed":
		if p := pwdPath(e.Payload.Payload.Pwd); p != "" {
			return rexEvent{kind: "pwd", pwd: p}, true
		}
	case "size_changed":
		return rexEvent{kind: "size", cols: e.Payload.Payload.Columns}, true
	}
	return rexEvent{}, false
}

// pwdPath turns the file:// URL a shell reports into a path.
func pwdPath(s string) string {
	if !strings.HasPrefix(s, "file://") {
		return s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return u.Path
}

func (a *app) gotEvent(ev rexEvent) {
	switch ev.kind {
	case "closed", "exited":
		// A pane that stands in for Claude's leaves it out of the window,
		// not closed, so this is the agent or shell itself going.
		a.quit = true
	case "process":
		// The agent may have exited, or one started in the shell.
		a.pollAt = time.Now()
		if a.host == nil {
			a.adoptAt = time.Now().Add(1500 * time.Millisecond)
		}
	case "pwd":
		if a.host == nil {
			a.shellCwd = ev.pwd
			a.followCd(ev.pwd)
		}
	case "size":
		a.anchorCols = ev.cols
	}
}

// followCd shows the folder the shell beside the tree went to: in the tree
// when it's in it, or as the new root, its repo's top when it has one.
func (a *app) followCd(dir string) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return
	}
	if dir != a.rootDir && relTo(a.rootDir, dir) == dir {
		root := dir
		if top := gitTop(dir); top != "" {
			root = top
		}
		a.reRoot(root)
		a.say("Following the shell to " + shortHome(root))
	}
	if dir != a.rootDir {
		if n := a.root.find(dir, true); n != nil {
			n.open = true
			a.selectNode(n)
		}
	}
	a.needsDraw = true
}

// followHost moves the tree with Claude. A /cd is a move you asked for: the
// tree goes where it went, at its repo's top when it's in one. A cd in a
// command only moves the tree when it lands in another repo, so a look
// around the folder of all your projects doesn't. f turns both off.
func (a *app) followHost() {
	if a.host == nil {
		return
	}
	if m, ok := a.host.(interface{ lastMove() (string, int) }); ok {
		if dir, n := m.lastMove(); n != a.hostMoves {
			a.hostMoves = n
			a.hostCwd = dir
			if a.follow && dir != "" {
				root := dir
				if top := gitTop(dir); top != "" {
					root = top
				}
				if root != a.rootDir {
					a.reRoot(root)
					a.say("Following " + a.hostName() + " to " + shortHome(root))
				}
			}
			return
		}
	}
	d := a.host.cwd()
	if d == "" || d == a.hostCwd {
		return
	}
	a.hostCwd = d
	if !a.follow || relTo(a.rootDir, d) != d || d == a.rootDir {
		return
	}
	if top := gitTop(d); top != "" && top != a.rootDir {
		a.reRoot(top)
		a.say("Following " + a.hostName() + " to " + shortHome(top))
	}
}

// reRoot makes dir the tree's root.
func (a *app) reRoot(dir string) {
	if dir == a.rootDir {
		return
	}
	a.rootDir = dir
	a.root = newRoot(dir)
	a.rows, a.cur, a.off = nil, 0, 0
	a.git = gitState{top: gitTop(dir)}
	a.gitBusy = false
	a.gitDue = time.Time{}
	a.sizes, a.sizing = map[string]dirSize{}, map[string]bool{}
}

// adopt takes up an agent that started in the shell beside the tree, the
// way a tree opened beside it would follow it. When it exits, the tree goes
// back to the shell.
func (a *app) adopt() {
	a.adoptAt = time.Time{}
	h := hostInBlock(a.claudeBlock)
	if h == nil || !h.interactive() {
		return
	}
	a.host, a.adopted = h, true
	a.tails, a.tailsAt = map[string]*tail{}, time.Time{}
	if d := h.cwd(); d != "" && relTo(a.rootDir, d) == d {
		if top := gitTop(d); top != "" {
			d = top
		}
		a.reRoot(d)
	}
	a.say("Following " + h.name())
}

// dropHost goes back to the shell when an adopted agent exits.
func (a *app) dropHost() {
	a.say(a.hostName() + " exited")
	a.host, a.adopted = nil, false
	a.tails = map[string]*tail{}
}

// minWidth is the fewest columns the tree wants: REXTREE_MIN_WIDTH, or 30.
func minWidth() int {
	if n, err := strconv.Atoi(os.Getenv("REXTREE_MIN_WIDTH")); err == nil {
		return n
	}
	return 30
}

// widen makes a tree that opened too narrow to read wider, when the pane
// beside it can spare the room: a percentage of a narrow pane can be a
// sliver. Borders keep columns from adding up, so it scales the tree's share
// by how far off it is, and tries again when the new width comes, up to
// three times.
func (a *app) widen() {
	need := minWidth()
	over := a.share > 0 && a.w > need+8 // widened past it
	if a.widenTries >= 3 || a.w == 0 || (a.w >= need && !over) || a.claudeBlock == "" {
		return
	}
	if a.anchorCols == 0 {
		var sz struct {
			Columns int `json:"columns"`
		}
		if call(a.claudeBlock, "block.method", map[string]any{"block_id": a.claudeBlock, "method": "size"}, &sz) != nil || sz.Columns == 0 {
			return
		}
		a.anchorCols = sz.Columns
	}
	a.widenTries++
	if !over && a.anchorCols-(need-a.w) < 60 {
		a.widenTries = 3
		return // the agent needs its room more
	}
	if a.share == 0 {
		a.share = float64(a.ratio) / 100
	}
	a.share = min(0.5, a.share*float64(need)/float64(a.w))
	self := a.self()
	s, err := sessionOf(self)
	if err != nil {
		return
	}
	before, after, ratio := a.claudeBlock, self, 1-a.share
	if a.side == "left" {
		before, after, ratio = self, a.claudeBlock, a.share
	}
	call(self, "session.resize_pane", map[string]any{
		"session_id": s, "direction": "horizontal",
		"before_block_id": before, "after_block_id": after, "ratio": ratio,
	}, nil)
}

// treeIn is the files pane that a state file says is beside block, if a
// tree runs in it and not the shell Rex starts there after a restart.
func treeIn(block string) string {
	prev, err := os.ReadFile(statePath(block))
	if err != nil {
		return ""
	}
	tree := strings.TrimSpace(string(prev))
	if !blockAlive(tree) {
		return ""
	}
	var pr struct {
		Foreground struct {
			Name string `json:"name"`
		} `json:"foreground"`
	}
	if call(tree, "block.method", map[string]any{"block_id": tree, "method": "process"}, &pr) == nil {
		if shells[strings.TrimPrefix(filepath.Base(pr.Foreground.Name), "-")] {
			return "" // the shell Rex starts in what was the tree's pane
		}
	}
	return tree
}

var shells = map[string]bool{"zsh": true, "bash": true, "fish": true, "sh": true, "dash": true, "nu": true, "elvish": true}
