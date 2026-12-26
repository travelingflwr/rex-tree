package main

// The host is the coding agent the tree stands beside. The tree follows its
// transcript to shimmer the files it reads and edits, and closes when it
// exits. Claude Code and Codex are hosts. Another harness plugs in with a
// type that implements harness, a case in findHost and hostInBlock, and a
// hook that runs `rextree hook NAME` when its sessions start.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type harness interface {
	name() string // for people: "Claude", "Codex"
	flag() string // the run flag that names it: --claude-pid, --codex-pid
	pid() int
	// update rereads which transcript is current. It's true when that
	// changed: /clear, /resume, a new Codex session in the same process.
	update() bool
	transcripts() []string
	events(line []byte) []event
	cwd() string
	interactive() bool // false for claude -p, codex exec and the like
}

// --- Claude Code ---

type claudeHost struct {
	s     session
	live  string // the folder Claude works in now: /cd and cd move it
	moved string // where the last /cd went
	moves int    // how many /cd the tree has seen
}

// moves says where the host's last /cd went, and how many there have been,
// so the tree can follow each one.
func (c *claudeHost) lastMove() (string, int) { return c.moved, c.moves }

func (c *claudeHost) name() string          { return "Claude" }
func (c *claudeHost) flag() string          { return "--claude-pid" }
func (c *claudeHost) pid() int              { return c.s.PID }
func (c *claudeHost) transcripts() []string { return c.s.transcripts() }
func (c *claudeHost) events(l []byte) []event {
	if d, moved := lineCwd(l); d != "" {
		c.live = d
		if moved {
			c.moved, c.moves = d, c.moves+1
		}
	}
	return toolEvents(l)
}
func (c *claudeHost) cwd() string {
	if c.live != "" {
		return c.live
	}
	return c.s.Cwd
}
func (c *claudeHost) interactive() bool { return c.s.Kind == "" || c.s.Kind == "interactive" }

func (c *claudeHost) update() bool {
	s, ok := readSession(c.s.PID)
	if !ok || s.SessionID == c.s.SessionID {
		return false
	}
	c.s, c.live = s, ""
	return true
}

// --- Codex ---

// codexHost follows a Codex process. Codex names its rollout only to its
// hooks, so `rextree hook codex` leaves the path in a file beside the
// tree's state; without it, the tree guesses as it does for other agents.
type codexHost struct {
	p       int
	block   string
	dir     string // where it started
	rollout string
	turnCwd string // the folder of the last turn, for relative paths
	guessAt time.Time
}

func newCodexHost(pid int, block string) *codexHost {
	c := &codexHost{p: pid, block: block, dir: cwdOf(pid)}
	c.update()
	return c
}

func (c *codexHost) name() string { return "Codex" }
func (c *codexHost) flag() string { return "--codex-pid" }
func (c *codexHost) pid() int     { return c.p }
func (c *codexHost) cwd() string {
	if c.turnCwd != "" {
		return c.turnCwd
	}
	return c.dir
}
func (c *codexHost) transcripts() []string { return nonEmpty(c.rollout) }
func (c *codexHost) events(l []byte) []event {
	return codexEvents(l, &c.turnCwd)
}
func (c *codexHost) interactive() bool { return codexInteractive(c.p) }

func (c *codexHost) update() bool {
	p := ""
	if data, err := os.ReadFile(codexHint(c.block)); err == nil {
		p = strings.TrimSpace(string(data))
	}
	if p == "" && (c.rollout == "" || time.Since(c.guessAt) > 5*time.Second) {
		c.guessAt = time.Now()
		p = codexRollout(&agent{PID: c.p, Cwd: c.dir})
	}
	if p == "" || p == c.rollout {
		return false
	}
	c.rollout, c.turnCwd = p, ""
	return true
}

// codexHint is where the hook leaves the path of a pane's Codex rollout.
func codexHint(block string) string { return statePath(block) + ".codex" }

// codexInteractive is false for codex exec, which has nobody to show a
// tree to.
func codexInteractive(pid int) bool {
	out, _ := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	f := strings.Fields(string(out))
	for _, w := range f[min(1, len(f)):] {
		if w == "exec" || w == "e" {
			return false
		}
		if !strings.HasPrefix(w, "-") {
			break
		}
	}
	return true
}

// --- Finding the host ---

// findHost walks up from pid to the nearest coding agent.
func findHost(pid int, block string) harness {
	for i := 0; i < 64 && pid > 1; i++ {
		if s, ok := readSession(pid); ok {
			return &claudeHost{s: s}
		}
		if isCodex(pid) {
			return newCodexHost(pid, block)
		}
		pid = parentOf(pid)
	}
	return nil
}

// hostInBlock finds the agent running in a Rex pane, for when Rex (the
// command palette) starts rextree instead of the agent. Codex is the pane's
// foreground process, as Rex sees it.
func hostInBlock(block string) harness {
	if s, ok := claudeInBlock(block); ok {
		return &claudeHost{s: s}
	}
	body, _ := json.Marshal(map[string]string{"block_id": block, "method": "process"})
	out, err := rex("api", "call", "-s", block, "block.method", string(body))
	if err != nil {
		return nil
	}
	var pr struct {
		Foreground struct {
			PID  int    `json:"pid"`
			Name string `json:"name"`
		} `json:"foreground"`
	}
	if json.Unmarshal(out, &pr) != nil || pr.Foreground.PID <= 0 {
		return nil
	}
	switch pr.Foreground.Name {
	case "codex":
		return newCodexHost(pr.Foreground.PID, block)
	case "agentpad-chat":
		// Its Claude Code doesn't have the pane's variables.
		if s, ok := sessionUnder(pr.Foreground.PID); ok {
			return &claudeHost{s: s}
		}
	}
	return nil
}

// isCodex is true for the Codex program in a pane: not the node launcher
// before it, and not the app server that runs its hooks and ! commands.
func isCodex(pid int) bool {
	out, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && filepath.Base(strings.TrimSpace(string(out))) == "codex" && !isCodexServer(pid)
}

// isCodexServer is true for Codex's app server.
func isCodexServer(pid int) bool {
	out, _ := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	return strings.Contains(string(out), "codex") && strings.Contains(string(out), "app-server")
}

// underCodexServer is true when Codex's app server started this process:
// a hook or a ! command. Its Rex variables belong to whichever pane started
// the server, so they can't be trusted.
func underCodexServer() bool {
	pid := os.Getppid()
	for i := 0; i < 64 && pid > 1; i++ {
		if isCodexServer(pid) {
			return true
		}
		pid = parentOf(pid)
	}
	return false
}

// codexPane finds the Rex pane of the Codex working in dir: one without a
// tree first, then the one working, then the one with the latest news.
func codexPane(dir string) *agent {
	scan, ok := scanAgents("")
	if !ok {
		return nil
	}
	dir = filepath.Clean(dir)
	better := func(g, p *agent) bool {
		if p == nil {
			return true
		}
		if gt, pt := g.hasTree(), p.hasTree(); gt != pt {
			return !gt
		}
		if gw, pw := g.State == "working", p.State == "working"; gw != pw {
			return gw
		}
		return g.Updated.After(p.Updated)
	}
	var pick *agent
	for _, g := range scan.agents {
		if g.App == "codex" && g.Cwd == dir && better(g, pick) {
			pick = g
		}
	}
	return pick
}

// cwdOf is a process's folder, or "" when it can't tell.
func cwdOf(pid int) string {
	if p, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd")); err == nil {
		return p
	}
	out, _ := exec.Command("lsof", "-a", "-d", "cwd", "-p", strconv.Itoa(pid), "-Fn").Output()
	for _, ln := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(ln, "n"); ok {
			return p
		}
	}
	return ""
}

// --- What Codex does to files ---

// codexCmdRe finds the shell commands code mode runs: exec_command({cmd: …})
// with the command in quotes or backticks.
var codexCmdRe = regexp.MustCompile("cmd\\s*:\\s*(?:'((?:[^'\\\\]|\\\\.)*)'|\"((?:[^\"\\\\]|\\\\.)*)\"|`((?:[^`\\\\]|\\\\.)*)`)")

// codexEvents returns the files a Codex rollout line touches: patches are
// edits, and the commands it runs read and write what they name. cwd is the
// last turn's folder, which the line may change.
func codexEvents(line []byte, cwd *string) []event {
	var v struct {
		Timestamp time.Time `json:"timestamp"`
		Type      string    `json:"type"`
		Payload   struct {
			Type      string `json:"type"`
			Name      string `json:"name"`
			Cwd       string `json:"cwd"`
			Input     string `json:"input"`
			Arguments string `json:"arguments"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &v) != nil {
		return nil
	}
	if v.Type == "turn_context" && v.Payload.Cwd != "" {
		*cwd = v.Payload.Cwd
		return nil
	}
	if v.Type != "response_item" || (v.Payload.Type != "custom_tool_call" && v.Payload.Type != "function_call") {
		return nil
	}
	at := v.Timestamp
	if at.IsZero() {
		at = time.Now()
	}
	var out []event
	add := func(p, dir string, k kind, tool string) {
		if p = absPath(p, dir); p != "" {
			out = append(out, event{p, k, tool, at})
		}
	}
	text := v.Payload.Input + v.Payload.Arguments
	for _, m := range codexPatchRe.FindAllStringSubmatch(text, -1) {
		add(strings.TrimSpace(m[1]+m[2]), *cwd, kWrite, "apply_patch")
	}
	shell := func(cmd, dir string) {
		for _, w := range bashPaths(cmd) {
			k := kRead
			if w.write {
				k = kWrite
			}
			add(w.path, dir, k, "shell")
		}
	}
	var args struct {
		Cmd     string          `json:"cmd"`
		Command json.RawMessage `json:"command"`
		Workdir string          `json:"workdir"`
	}
	if json.Unmarshal([]byte(v.Payload.Arguments), &args) == nil {
		dir := args.Workdir
		if dir == "" {
			dir = *cwd
		}
		var argv []string
		if args.Cmd != "" {
			shell(args.Cmd, dir)
		} else if json.Unmarshal(args.Command, &argv) == nil && len(argv) > 0 {
			shell(argv[len(argv)-1], dir) // ["bash", "-lc", "…"]
		}
	}
	if v.Payload.Type == "custom_tool_call" && v.Payload.Name == "exec" {
		for _, m := range codexCmdRe.FindAllStringSubmatch(v.Payload.Input, -1) {
			shell(m[1]+m[2]+m[3], *cwd)
		}
	}
	return out
}
