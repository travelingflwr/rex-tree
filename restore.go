package main

// Restore: when Rex restarts, it puts every pane back where it was but
// starts a plain shell in each, so a tree's pane comes back as a shell
// labelled "files". `rextree init` prints a line for the shell's startup
// file that runs `rextree resume` there, which turns the pane back into the
// tree beside the pane it stood beside, or closes it when that's gone.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// initCmd prints the shell code; it works in zsh and bash.
func initCmd(args []string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if p, err := filepath.EvalSymlinks(self); err == nil && !strings.Contains(p, "/Cellar/") {
		self = p
	}
	q := "'" + strings.ReplaceAll(self, "'", `'\''`) + "'"
	fmt.Printf(`# rextree: after Rex restarts, a file tree's pane starts as a plain shell;
# this turns it back into the tree, or closes it. In ~/.zshrc or ~/.bashrc:
#   eval "$(rextree init zsh)"
if [[ $- == *i* && -t 1 && -n $REX_BLOCK && -z $CLAUDECODE && ${REXTREE_AUTO:-1} != 0 && -x %s ]]; then
  %s resume && exit
fi
`, q, q)
	return nil
}

// resumeCmd runs in a shell's startup. It exits 3 at once, doing nothing,
// unless the shell is in a tree's pane.
func resumeCmd() error {
	self := os.Getenv("REX_BLOCK")
	if self == "" || os.Getenv("REXTREE_AUTO") == "0" {
		os.Exit(3)
	}
	var d struct {
		Block struct {
			Label string `json:"label"`
		} `json:"block"`
	}
	if call(self, "session.describe_block", map[string]any{"block_id": self}, &d) != nil || d.Block.Label != "files" {
		os.Exit(3)
	}
	closeSelf := func() error {
		s, _ := sessionOf(self)
		return call(self, "block.close", map[string]any{"session_id": s, "block_id": self}, nil)
	}
	anchor, side := treeAnchor(self)
	if anchor == "" || placement(anchor) != "placed" {
		return closeSelf()
	}
	if t := treeIn(anchor); t != "" && t != self {
		return closeSelf() // a new tree opened beside it first
	}
	host := hostInBlock(anchor)
	dir := ""
	if host != nil {
		dir = host.cwd()
	}
	if dir == "" {
		var pr struct {
			Foreground struct {
				Cwd string `json:"cwd"`
			} `json:"foreground"`
		}
		call(anchor, "block.method", map[string]any{"block_id": anchor, "method": "process"}, &pr)
		dir = pr.Foreground.Cwd
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if top := gitTop(dir); top != "" {
		dir = top
	}
	state := statePath(anchor)
	os.MkdirAll(filepath.Dir(state), 0o755)
	os.WriteFile(state, []byte(self+"\n"), 0o644)
	run := []string{"--claude-block", anchor, "--side", side}
	if host != nil {
		run = append(run, host.flag(), strconv.Itoa(host.pid()))
	}
	return runCmd(append(run, dir))
}

// treeAnchor finds the pane the tree in self stood beside: the one its
// state file names, or else the pane across the split that holds it. side
// is the tree's side of that pane.
func treeAnchor(self string) (anchor, side string) {
	var view map[string]any
	if call(self, "session.view", map[string]any{}, &view) != nil {
		return "", ""
	}
	dir := filepath.Dir(statePath(self))
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if strings.HasSuffix(e.Name(), ".codex") {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && strings.TrimSpace(string(b)) == self {
				anchor = "block:" + strings.TrimPrefix(e.Name(), "block_")
				break
			}
		}
	}
	var walk func(n map[string]any) bool
	walk = func(n map[string]any) bool {
		sp, _ := n["split"].(map[string]any)
		if sp == nil {
			return false
		}
		before, _ := sp["before"].(map[string]any)
		after, _ := sp["after"].(map[string]any)
		for i, pair := range [][2]map[string]any{{before, after}, {after, before}} {
			if pair[0]["block_id"] == self {
				side = []string{"left", "right"}[i]
				if anchor == "" {
					anchor = firstLeaf(pair[1])
				}
				return true
			}
		}
		return walk(before) || walk(after)
	}
	wins, _ := view["windows"].([]any)
	for _, w := range wins {
		wm, _ := w.(map[string]any)
		layers, _ := wm["layers"].([]any)
		for _, l := range layers {
			lm, _ := l.(map[string]any)
			if lay, _ := lm["layout"].(map[string]any); lay != nil && walk(lay) {
				return anchor, sideOr(side)
			}
		}
	}
	return anchor, sideOr(side)
}

func firstLeaf(n map[string]any) string {
	if n == nil {
		return ""
	}
	if b, ok := n["block_id"].(string); ok {
		return b
	}
	sp, _ := n["split"].(map[string]any)
	if sp == nil {
		return ""
	}
	before, _ := sp["before"].(map[string]any)
	if b := firstLeaf(before); b != "" {
		return b
	}
	after, _ := sp["after"].(map[string]any)
	return firstLeaf(after)
}
