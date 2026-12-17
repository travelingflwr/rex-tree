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
)

var version = "dev"

const usage = `rextree: a live file tree for Claude Code, in a Rex pane.

Usage:
  rextree open [DIR]    open the tree beside this Claude Code session
                        (run it from Claude: ! rextree open)
  rextree [DIR]         show the tree in this pane
  rextree update        update to the latest release
  rextree hook          Claude Code's SessionStart hook: opens the tree
                        when a session starts (the plugin sets it up)
  rextree back          from a file the tree opened (nvim maps Esc Esc to it):
                        bring Claude's pane back in its place
  rextree mention FILE [FIRST-LAST]
                        from a file the tree opened (nvim's :Claude runs it):
                        put @FILE in Claude's prompt and bring Claude back
  rextree agents        print the Claude Code and Codex agents in Rex, as JSON
  rextree --version

Options for open:
  --ratio N             the tree's share of the pane, in percent (default 28)
  --block BLOCK         open beside the Claude Code in this Rex pane instead
                        of the one that ran it (the palette action uses it);
                        beside another agent, such as Codex, give DIR too
  --side left|right     which side of Claude the tree opens on (default
                        right, or $REXTREE_SIDE); m in the tree moves it

The tree follows the Claude Code session it was opened beside: the files
Claude edits shimmer orange and the ones it reads purple, folders open to
show them, and the pane closes when Claude exits. Press ? in it for keys.

Enter on a file opens it in the place of Claude's pane, which keeps running:
Markdown in rdxt, the rest in $EDITOR. Quitting brings Claude back, and so
does Esc Esc in nvim, which keeps its buffers for the next file. In the
tree, b switches between Claude and nvim, d diffs a file against git HEAD
in nvim, and m moves the tree to Claude's other side. Set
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
		hookCmd()
	case "update":
		exit(updateCmd())
	case "hold":
		exit(holdCmd(args[1:]))
	case "back":
		exit(backCmd())
	case "mention":
		exit(mentionCmd(args[1:]))
	case "agents":
		exit(agentsCmd())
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
	if *pid == 0 {
		// Run by hand from Claude's pane: follow that Claude.
		if s, ok := findClaude(os.Getppid()); ok {
			*pid = s.PID
		}
	}
	a := newApp(dir, *pid, *block)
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
	side := fs.String("side", os.Getenv("REXTREE_SIDE"), "")
	agentPID := fs.Int("agent-pid", 0, "")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%v\n\n%s", err, usage)
	}
	if *side != "" && *side != "left" && *side != "right" {
		return fmt.Errorf("--side is left or right, not %q", *side)
	}
	var s session
	var found bool
	block := *target
	if block != "" {
		// Another agent, such as Codex, needs its folder named.
		if s, found = claudeInBlock(block); !found && fs.NArg() == 0 {
			return fmt.Errorf("there's no Claude Code running in this pane")
		}
	} else {
		adoptRexEnv()
		block = os.Getenv("REX_BLOCK")
		if block == "" {
			return fmt.Errorf("this isn't a Rex pane (no REX_BLOCK); rextree opens beside Claude Code in Rex")
		}
		s, found = findClaude(os.Getppid())
	}
	if found && s.Kind != "" && s.Kind != "interactive" {
		return nil // claude -p and the like: nobody to show a tree to
	}
	dir := ""
	switch {
	case fs.NArg() > 0:
		dir = fs.Arg(0)
	case found:
		dir = s.Cwd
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
	if prev, err := os.ReadFile(state); err == nil && blockAlive(strings.TrimSpace(string(prev))) {
		if !quiet {
			fmt.Println("The tree is already open beside this pane.")
		}
		return nil
	}

	self, err := os.Executable()
	if err != nil {
		return err
	}
	run := []string{self, "--claude-block", block, "--side", sideOr(*side), "--ratio", strconv.Itoa(*ratio)}
	if found {
		run = append(run, "--claude-pid", strconv.Itoa(s.PID))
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

// hookCmd is Claude Code's SessionStart hook. It never prints to stdout
// (Claude would read it) and never fails the session.
func hookCmd() {
	var in struct {
		Source string `json:"source"`
		Cwd    string `json:"cwd"`
	}
	json.NewDecoder(io.LimitReader(os.Stdin, 1<<20)).Decode(&in)
	if os.Getenv("REXTREE_AUTO") == "0" || in.Source == "clear" || in.Source == "compact" {
		return // the tree follows /clear and compaction on its own
	}
	adoptRexEnv()
	if os.Getenv("REX_BLOCK") == "" {
		return
	}
	var args []string
	if in.Cwd != "" {
		if top := gitTop(in.Cwd); top != "" {
			args = []string{top}
		} else {
			args = []string{in.Cwd}
		}
	}
	if err := openCmd(args, true); err != nil {
		fmt.Fprintln(os.Stderr, "rextree:", err)
	}
}
