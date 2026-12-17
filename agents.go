package main

// Agents: the other Claude Code and Codex sessions running in Rex. The tree
// marks the folders they work in and the files they edit, and jumps to them.
//
// One Lua script, run with `rex do`, reads every pane's program status,
// foreground process and title in a single round trip (about 20 ms), so the
// tree can ask often without loading Rex.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// agentsLua lists every terminal pane whose program reports a status.
const agentsLua = `
local out = {}
local list = rex.call("session.list") or {sessions = {}}
for _, s in ipairs(list.sessions) do
  -- A script is attached only to its own session; others need attaching.
  local attached = s.session_id ~= rex.session_id and rex.call("session.attach", {session_id = s.session_id})
  local bl = rex.call("session.list_blocks", {session_id = s.session_id})
  for _, b in ipairs(bl and bl.blocks or {}) do
    if b.creator_name == "com.superlogical.terminal" then
      local function m(name)
        return rex.call("block.method", {session_id = s.session_id, block_id = b.block_id, method = name})
      end
      local st = m("program_status")
      local rec = st and st.records and st.records[1]
      local app = rec and (rec.effective_app or rec.app)
      if app then
        local pr = m("process")
        local fg = pr and pr.foreground
        local t = m("title")
        out[#out + 1] = {
          session_id = s.session_id, session = s.label, block_id = b.block_id,
          window_id = b.window_id, placement = b.placement, owner = b.owner,
          app = app, state = rec.state, kind = rec.kind, msg = rec.msg, updated_at = rec.updated_at,
          pid = fg and fg.pid, process = fg and fg.name, cwd = fg and fg.cwd,
          title = t and t.title,
        }
      elseif b.block_id == rex.args.self then
        out[#out + 1] = {block_id = b.block_id, owner = b.owner, self = true}
      end
    end
  end
  if attached then rex.call("session.detach", {session_id = s.session_id}) end
end
return out
`

type agent struct {
	SessionID string    `json:"session_id"`
	Session   string    `json:"session"`
	Block     string    `json:"block_id"`
	Window    string    `json:"window_id"`
	Placement string    `json:"placement"`
	Owner     string    `json:"owner"`
	App       string    `json:"app"`
	State     string    `json:"state"`
	Kind      string    `json:"kind"`
	Msg       string    `json:"msg"`
	Updated   time.Time `json:"updated_at"`
	PID       int       `json:"pid"`
	Process   string    `json:"process"`
	Cwd       string    `json:"cwd"`
	Title     string    `json:"title"`
	Self      bool      `json:"self"`
}

// isAgent is true for the coding agents the tree knows: Claude Code and Codex.
func (g *agent) isAgent() bool { return g.App == "claude-code" || g.App == "codex" }

// shownState is the state to show. An agent reports done when its turn ends
// and never that you read the result, so a day later it counts as idle.
func (g *agent) shownState() string {
	switch g.State {
	case "working", "blocked", "error":
		return g.State
	case "done":
		if time.Since(g.Updated) < 24*time.Hour {
			return "done"
		}
	}
	return "idle"
}

// stateRank orders agents: the ones that need you first.
var stateRank = map[string]int{"blocked": 0, "error": 1, "working": 2, "done": 3, "idle": 4}

// name is a short label: the terminal title the agent set, or its status.
func (g *agent) name() string {
	t := strings.TrimSpace(strings.TrimLeft(g.Title, "✳✶✻✽✢·*⠀⠁⠂⠄⡀⢀⠠⠐⠈ "))
	for _, s := range []string{t, g.Msg, g.Session} {
		switch strings.ToLower(s) {
		case "", "shell", "claude", "claude code", "codex", strings.ToLower(filepath.Base(g.Cwd)):
			continue // a default title says nothing
		}
		{
			return s
		}
	}
	return g.App
}

func (g *agent) short() string {
	if g.App == "claude-code" {
		return "claude"
	}
	return g.App
}

// agentScan is one look at Rex: the agents, and the client that owns the
// tree's own pane (the app the tree is used from).
type agentScan struct {
	agents []*agent
	owner  string
	at     time.Time
}

// scanAgents asks Rex for every agent pane.
func scanAgents(self string) (agentScan, bool) {
	out, err := exec.Command(rexBin(), "--autostart=false", "do", "-e", agentsLua, "self="+self, "--json").Output()
	if err != nil {
		return agentScan{}, false
	}
	var all []*agent
	if json.Unmarshal(out, &all) != nil {
		return agentScan{}, false
	}
	scan := agentScan{at: time.Now()}
	for _, g := range all {
		if g.Block == self {
			scan.owner = g.Owner
		}
		if g.Self || !g.isAgent() {
			continue
		}
		g.Cwd = filepath.Clean(g.Cwd)
		scan.agents = append(scan.agents, g)
	}
	sort.SliceStable(scan.agents, func(i, j int) bool {
		a, b := scan.agents[i], scan.agents[j]
		if ra, rb := stateRank[a.shownState()], stateRank[b.shownState()]; ra != rb {
			return ra < rb
		}
		return a.Updated.After(b.Updated)
	})
	return scan, true
}

// --- What other agents edit ---

// otherEdit is a file another agent wrote to.
type otherEdit struct {
	who string // the agent's name
	at  time.Time
}

// agentLog follows one agent's transcript for the files it edits.
type agentLog struct {
	block string
	app   string
	key   string // what the transcript was found from, to notice /clear and the like
	tails []*tail
	cwd   string // Codex: the folder of the last turn, for relative paths
}

// transcriptsOf finds an agent's transcripts, and a key that changes when
// they do. Claude Code names its session in ~/.claude/sessions/<pid>.json.
// Codex says nothing about which file is whose, so the tree takes the one
// the process resumed, or the newest one started in its folder after it.
func transcriptsOf(g *agent) (string, []string) {
	switch g.App {
	case "claude-code":
		s, ok := readSession(g.PID)
		if !ok {
			return "", nil
		}
		return s.SessionID, s.transcripts()
	case "codex":
		p := codexRollout(g)
		return p, nonEmpty(p)
	}
	return "", nil
}

func nonEmpty(p string) []string {
	if p == "" {
		return nil
	}
	return []string{p}
}

func codexHome() string {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func codexRollout(g *agent) string {
	sessions := filepath.Join(codexHome(), "sessions")
	args, _ := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(g.PID)).Output()
	if strings.Contains(string(args), "resume") {
		if id := uuidRe.FindString(string(args)); id != "" {
			found, _ := filepath.Glob(filepath.Join(sessions, "*", "*", "*", "rollout-*"+id+".jsonl"))
			if len(found) > 0 {
				return found[0]
			}
		}
	}
	// The newest rollout of the last two days whose session started in the
	// agent's folder.
	var best string
	var bestAt time.Time
	for d := 0; d < 2; d++ {
		day := time.Now().AddDate(0, 0, -d).Format("2006/01/02")
		files, _ := filepath.Glob(filepath.Join(sessions, filepath.FromSlash(day), "rollout-*.jsonl"))
		for _, f := range files {
			st, err := os.Stat(f)
			if err != nil || !st.ModTime().After(bestAt) || codexCwd(f) != g.Cwd {
				continue
			}
			best, bestAt = f, st.ModTime()
		}
	}
	return best
}

// codexCwd reads the folder from a rollout's first line, its session_meta.
func codexCwd(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	n, _ := f.Read(buf)
	line := buf[:n]
	if i := strings.IndexByte(string(line), '\n'); i >= 0 {
		line = line[:i]
	}
	var v struct {
		Payload struct {
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	json.Unmarshal(line, &v)
	return filepath.Clean(v.Payload.Cwd)
}

// codexPatchRe finds the files a Codex patch adds, changes, deletes or moves
// to, in an apply_patch call or in a patch that code mode builds as a string.
var codexPatchRe = regexp.MustCompile(`\*\*\* (?:Add|Update|Delete) File: ([^\n\\"]+)|\*\*\* Move to: ([^\n\\"]+)`)

// codexEdits returns the files a Codex rollout line writes, as best it can:
// patches, and shell redirections and sed -i in the commands it runs.
func codexEdits(line []byte, l *agentLog) ([]string, time.Time) {
	var v struct {
		Timestamp time.Time `json:"timestamp"`
		Type      string    `json:"type"`
		Payload   struct {
			Type      string `json:"type"`
			Cwd       string `json:"cwd"`
			Input     string `json:"input"`
			Arguments string `json:"arguments"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &v) != nil {
		return nil, time.Time{}
	}
	if v.Type == "turn_context" && v.Payload.Cwd != "" {
		l.cwd = v.Payload.Cwd
		return nil, time.Time{}
	}
	if v.Type != "response_item" || (v.Payload.Type != "custom_tool_call" && v.Payload.Type != "function_call") {
		return nil, time.Time{}
	}
	text := v.Payload.Input + v.Payload.Arguments
	var out []string
	for _, m := range codexPatchRe.FindAllStringSubmatch(text, -1) {
		p := strings.TrimSpace(m[1] + m[2])
		if p = absPath(p, l.cwd); p != "" {
			out = append(out, p)
		}
	}
	var args struct {
		Cmd     string `json:"cmd"`
		Workdir string `json:"workdir"`
	}
	if json.Unmarshal([]byte(v.Payload.Arguments), &args) == nil && args.Cmd != "" {
		dir := args.Workdir
		if dir == "" {
			dir = l.cwd
		}
		for _, w := range bashPaths(args.Cmd) {
			if w.write {
				if p := absPath(w.path, dir); p != "" {
					out = append(out, p)
				}
			}
		}
	}
	return out, v.Timestamp
}

// claudeEdits returns the files a Claude Code transcript line writes.
func claudeEdits(line []byte) ([]string, time.Time) {
	var out []string
	var at time.Time
	for _, ev := range toolEvents(line) {
		if ev.kind == kWrite {
			out, at = append(out, ev.path), ev.at
		}
	}
	return out, at
}

// agentsCmd prints the agents Rex runs, as JSON.
func agentsCmd() error {
	adoptRexEnv()
	out, err := exec.Command(rexBin(), "--autostart=false", "do", "-e", agentsLua, "self="+os.Getenv("REX_BLOCK"), "--json").CombinedOutput()
	if err != nil {
		return fmt.Errorf("rex: %s", strings.TrimSpace(string(out)))
	}
	scan, ok := scanAgents(os.Getenv("REX_BLOCK"))
	if !ok {
		return fmt.Errorf("couldn't read Rex's answer: %.300s", out)
	}
	type row struct {
		*agent
		Shown string `json:"shown_state"`
		Name  string `json:"name"`
	}
	rows := []row{}
	for _, g := range scan.agents {
		rows = append(rows, row{g, g.shownState(), g.name()})
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(rows)
}
