// rextree is a live file tree for Claude Code in a Rex pane: git status,
// and a shimmer on the files Claude reads and edits.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var version = "dev"

const usage = `rextree: a live file tree for Claude Code and Codex, in a Rex pane.

Usage:
  rextree open [DIR]    open the tree beside this Claude Code or Codex
                        session (run it from the agent: ! rextree open)
  rextree [DIR]         show the tree in this pane
  rextree update        update to the latest release
  rextree hook          Claude Code's SessionStart hook: opens the tree
                        when a session starts (the plugin sets it up)
  rextree hook codex    the same for Codex
  rextree setup codex   add that hook to Codex's hooks.json
                        (--remove takes it out)
  rextree back          from a file the tree opened (nvim maps Esc Esc to it):
                        bring Claude's pane back in its place
  rextree mention FILE [FIRST-LAST]
                        from a file the tree opened (nvim's :Claude runs it):
                        put @FILE in Claude's prompt and bring Claude back
  rextree agents        print the Claude Code and Codex agents in Rex, as JSON
  rextree doctor        check what the tree needs, and say how to fix it
                        (--json for scripts)
  rextree init zsh      shell code for ~/.zshrc or ~/.bashrc: after Rex
                        restarts, trees come back (eval "$(rextree init zsh)")
  rextree --version

Options for open:
  --ratio N             the tree's share of the pane, in percent (default 28)
  --block BLOCK         open beside the agent in this Rex pane instead of
                        the one that ran it (the palette action uses it);
                        beside an agent it doesn't know, give DIR too
  --side left|right     which side of Claude the tree opens on (default
                        right, or $REXTREE_SIDE); m in the tree moves it

The tree follows the Claude Code or Codex session it was opened beside:
the files the agent edits shimmer orange and the ones it reads purple,
folders open to show them, and the pane closes when the agent exits. Press ? in it for keys.

Enter on a file opens it in the place of Claude's pane, which keeps running:
Markdown in rdxt, the rest in $EDITOR. Quitting brings Claude back, and so
does Esc Esc in nvim, which keeps its buffers for the next file. In the
tree, b switches between Claude and nvim, d diffs a file against git HEAD
in nvim, and m moves the tree to Claude's other side. Right-click a file,
or press x, for a menu with every app that opens it. Set
REXTREE_OPEN=float to open files in a floating window instead.

Set REXTREE_AUTO=0 to stop the hook opening it.
`

func main() {
	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "-h", "--help", "help":
		fmt.Print(usage)
	case "-v", "--version", "version":
		fmt.Println("rextree", version)
	case "open":
		exit(openCmd(args[1:], false))
	case "hook":
		hookCmd(args[1:])
	case "update":
		exit(updateCmd())
	case "setup":
		exit(setupCmd(args[1:]))
	case "hold":
		exit(holdCmd(args[1:]))
	case "back":
		exit(backCmd())
	case "mention":
		exit(mentionCmd(args[1:]))
	case "agents":
		exit(agentsCmd())
	case "doctor":
		exit(doctorCmd(args[1:]))
	case "init":
		exit(initCmd(args[1:]))
	case "resume":
		exit(resumeCmd())
	default:
		exit(runCmd(args))
	}
}

func exit(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "rextree:", err)
		os.Exit(1)
	}
}

// runCmd shows the tree in this terminal.
func runCmd(args []string) error {
	fs := flag.NewFlagSet("rextree", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pid := fs.Int("claude-pid", 0, "")
	codexPID := fs.Int("codex-pid", 0, "")
	block := fs.String("claude-block", "", "")
	agentPID := fs.Int("agent-pid", 0, "")
	side := fs.String("side", "right", "")
	ratio := fs.Int("ratio", 28, "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%v\n\n%s", err, usage)
	}
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("%s isn't a folder", dir)
	}
	adoptRexEnv()
	var host harness
	switch {
	case *pid > 0:
		if s, ok := readSession(*pid); ok {
			host = &claudeHost{s: s}
		} else {
			host = &claudeHost{s: session{PID: *pid}}
		}
	case *codexPID > 0:
		host = newCodexHost(*codexPID, *block)
	default:
		// Run by hand from an agent's pane: follow that agent.
		host = findHost(os.Getppid(), os.Getenv("REX_BLOCK"))
	}
	a := newApp(dir, host, *block)
	a.hostPID = *agentPID
	a.side, a.ratio = sideOr(*side), *ratio
	return a.run()
}

// sideOr is the side the tree opens on: right unless left.
func sideOr(s string) string {
	if s == "left" {
		return "left"
	}
	return "right"
}

// openCmd opens the tree in a pane beside the Claude Code that runs it.
func openCmd(args []string, quiet bool) error {
	fs := flag.NewFlagSet("rextree open", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	ratio := fs.Int("ratio", 28, "")
	target := fs.String("block", "", "")
	side := fs.String("side", "", "")
	agentPID := fs.Int("agent-pid", 0, "")
	codexPID := fs.Int("codex-pid", 0, "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%v\n\n%s", err, usage)
	}
	if *side == "" {
		*side = os.Getenv("REXTREE_SIDE")
	}
	if *side != "" && *side != "left" && *side != "right" {
		return fmt.Errorf("--side is left or right, not %q", *side)
	}
	var host harness
	block := *target
	if block != "" && *codexPID > 0 {
		host = newCodexHost(*codexPID, block)
	} else if block != "" {
		// An agent the tree doesn't follow needs its folder named.
		if host = hostInBlock(block); host == nil && fs.NArg() == 0 {
			return fmt.Errorf("there's no Claude Code or Codex running in this pane")
		}
	} else if underCodexServer() {
		// A command in Codex: its app server ran it, outside the pane.
		forgetRexPane()
		cwd, _ := os.Getwd()
		g := codexPane(cwd)
		if g == nil {
			return fmt.Errorf("couldn't find this Codex's pane in Rex (looked for Codex in %s)", cwd)
		}
		block, host = g.Block, newCodexHost(g.PID, g.Block)
		adoptAgentEnv(g.PID)
	} else {
		adoptRexEnv()
		block = os.Getenv("REX_BLOCK")
		if block == "" {
			return fmt.Errorf("this isn't a Rex pane (no REX_BLOCK); rextree opens beside Claude Code or Codex in Rex")
		}
		host = findHost(os.Getppid(), block)
	}
	if host != nil && !host.interactive() {
		return nil // claude -p, codex exec and the like: nobody to show a tree to
	}
	dir := ""
	switch {
	case fs.NArg() > 0:
		dir = fs.Arg(0)
	case host != nil && host.cwd() != "":
		dir = host.cwd()
	default:
		dir, _ = os.Getwd()
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if fs.NArg() == 0 {
		if top := gitTop(dir); top != "" {
			dir = top // the whole repo, from wherever Claude started in it
		}
	}

	// One tree per Claude pane.
	state := statePath(block)
	if treeIn(block) != "" {
		if !quiet {
			fmt.Println("The tree is already open beside this pane.")
		}
		return nil
	}

	self, err := os.Executable()
	if err != nil {
		return err
	}
	run := []string{self}
	// The tree runs in Rex's environment, not the shell's: pass on the
	// settings it reads.
	var pass []string
	for _, k := range []string{"REXTREE_OPEN", "REXTREE_ICONS", "REXTREE_MENU", "REXTREE_MIN_WIDTH", "REXTREE_EVENTS"} {
		if v := os.Getenv(k); v != "" {
			pass = append(pass, k+"="+v)
		}
	}
	if len(pass) > 0 {
		run = append(append([]string{"env"}, pass...), run...)
	}
	run = append(run, "--claude-block", block, "--side", sideOr(*side), "--ratio", strconv.Itoa(*ratio))
	if host != nil {
		run = append(run, host.flag(), strconv.Itoa(host.pid()))
	} else if *agentPID > 0 {
		run = append(run, "--agent-pid", strconv.Itoa(*agentPID))
	}
	run = append(run, dir)
	a := []string{"split", "-s", block, "-b", block, "--split", sideOr(*side), "--focus=false", "--ratio", strconv.Itoa(*ratio),
		"--label", "files", "-c", dir, "--json", "--"}
	out, err := rex(append(a, run...)...)
	if err != nil {
		return err
	}
	var res struct {
		Blocks []string `json:"block_ids"`
	}
	if json.Unmarshal(out, &res) == nil && len(res.Blocks) > 0 {
		os.MkdirAll(filepath.Dir(state), 0o755)
		os.WriteFile(state, []byte(res.Blocks[0]+"\n"), 0o644)
	}
	if !quiet {
		fmt.Println("Opened the file tree for", dir)
	}
	return nil
}

const installScript = "https://raw.githubusercontent.com/travelingflwr/rex-tree/main/install.sh"

// updateCmd runs the install script again, into the folder this rextree is in.
func updateCmd() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	if strings.Contains(self, "/Cellar/") || strings.Contains(self, "/homebrew/") {
		return fmt.Errorf("this rextree is from Homebrew; run: brew upgrade rextree")
	}
	cmd := exec.Command("sh", "-c", "curl -fsSL "+installScript+" | sh")
	cmd.Env = append(os.Environ(), "REXTREE_DIR="+filepath.Dir(self))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// statePath is where open remembers the tree it opened beside a pane.
func statePath(block string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	name := strings.NewReplacer(":", "_", "/", "_").Replace(block)
	return filepath.Join(dir, "rex-tree", name)
}

// hookCmd is the SessionStart hook of Claude Code (`rextree hook`) and of
// Codex (`rextree hook codex`). It never prints to stdout (the agent would
// read it) and never fails the session.
func hookCmd(args []string) {
	var in struct {
		Source     string `json:"source"`
		Cwd        string `json:"cwd"`
		Transcript string `json:"transcript_path"`
		SessionID  string `json:"session_id"`
	}
	raw, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if bg := os.Getenv("REXTREE_HOOK_INPUT"); bg != "" {
		raw = []byte(bg)
	}
	json.Unmarshal(raw, &in)
	if os.Getenv("REXTREE_AUTO") == "0" || in.Source == "compact" {
		return
	}
	if len(args) > 0 && args[0] == "codex" {
		forgetRexPane()
		if os.Getenv("REXTREE_HOOK_INPUT") == "" {
			// Codex may run the hook before its pane says it's Codex, and
			// waits for hooks, so the looking goes on in the background.
			self, err := os.Executable()
			if err != nil {
				return
			}
			cmd := exec.Command(self, "hook", "codex")
			cmd.Env = append(os.Environ(), "REXTREE_HOOK_INPUT="+string(raw))
			detach(cmd)
			if cmd.Start() == nil {
				cmd.Process.Release()
			}
			return
		}
		for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			if codexHook(in.Cwd, in.Transcript, in.SessionID) {
				return
			}
		}
		return
	}
	adoptRexEnv()
	if os.Getenv("REX_BLOCK") == "" || in.Source == "clear" {
		return // the tree follows /clear on its own
	}
	var dir []string
	if in.Cwd != "" {
		if top := gitTop(in.Cwd); top != "" {
			dir = []string{top}
		} else {
			dir = []string{in.Cwd}
		}
	}
	if err := openCmd(dir, true); err != nil {
		fmt.Fprintln(os.Stderr, "rextree:", err)
	}
}

// codexHook opens the tree beside the Codex whose session started. Codex
// runs hooks in its app server, not in the pane, and the server keeps the
// Rex variables of whichever pane started it, so the pane comes from Rex:
// a Codex in the session's folder, without a tree, and the one that most
// recently started working.
func codexHook(cwd, transcript, sessionID string) bool {
	if cwd == "" {
		return true // nothing to look for
	}
	pick := codexPane(cwd)
	if pick == nil {
		return false
	}
	// The app server isn't the shell Codex started in: take rextree's
	// settings from the Codex in the pane, as the Claude hook does.
	adoptAgentEnv(pick.PID)
	if os.Getenv("REXTREE_AUTO") == "0" {
		return true
	}
	// Tell the tree which rollout is this session's: Codex starts a new one
	// on /new and /resume, in the same process.
	p := transcript
	if p == "" && sessionID != "" {
		found, _ := filepath.Glob(filepath.Join(codexHome(), "sessions", "*", "*", "*", "rollout-*"+sessionID+".jsonl"))
		if len(found) > 0 {
			p = found[0]
		}
	}
	if p != "" {
		os.MkdirAll(filepath.Dir(codexHint(pick.Block)), 0o755)
		os.WriteFile(codexHint(pick.Block), []byte(p+"\n"), 0o644)
	}
	if pick.hasTree() {
		return true
	}
	dir := cwd
	if top := gitTop(cwd); top != "" {
		dir = top
	}
	if err := openCmd([]string{"--block", pick.Block, "--codex-pid", strconv.Itoa(pick.PID), dir}, true); err != nil {
		fmt.Fprintln(os.Stderr, "rextree:", err)
	}
	return true
}

// hasTree is true when a tree is open beside the agent's pane.
func (g *agent) hasTree() bool {
	return treeIn(g.Block) != ""
}

// forgetRexPane drops the Rex pane variables Codex's app server passes on:
// they name whichever pane started the server, which may be long closed,
// and rex then can't tell which session is meant.
func forgetRexPane() {
	os.Unsetenv("REX_BLOCK")
	os.Unsetenv("REX_SESSION")
}

// adoptAgentEnv takes rextree's settings from the agent's process, when
// this one runs outside the agent's shell (Codex's app server).
func adoptAgentEnv(pid int) {
	for _, k := range []string{"REXTREE_SIDE", "REXTREE_OPEN", "REXTREE_ICONS", "REXTREE_AUTO", "REXTREE_MENU", "REXTREE_MIN_WIDTH", "REXTREE_EVENTS"} {
		if os.Getenv(k) == "" {
			if v := envOf(pid, k); v != "" {
				os.Setenv(k, v)
			}
		}
	}
}
