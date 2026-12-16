package main

// Swap: a file opens in the place of Claude's pane, the way neo-tree opens
// files beside it. Claude's pane leaves the window but keeps running, and it
// comes back when the editor or viewer exits, or on Esc Esc in nvim.
//
// The program that takes Claude's place always runs under `rextree hold`,
// which puts Claude back before it exits: Rex closes a pane whose program
// exits, but it leaves a pane it took out of the window out.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

const shellFlavor = "com.superlogical.terminal.shell"

// call runs a Rex API method in the session that holds block.
func call(block, method string, args map[string]any, res any) error {
	body, _ := json.Marshal(args)
	out, err := rex("api", "call", "-s", block, method, string(body))
	if err != nil {
		return err
	}
	if res != nil {
		return json.Unmarshal(out, res)
	}
	return nil
}

// placement is "placed" or "detached", or "" when Rex has no such block.
func placement(block string) string {
	if block == "" {
		return ""
	}
	var res struct {
		Block struct {
			Placement string `json:"placement"`
		} `json:"block"`
	}
	if call(block, "session.describe_block", map[string]any{"block_id": block}, &res) != nil {
		return ""
	}
	return res.Block.Placement
}

// sessionOf returns the ID of the session that holds block.
func sessionOf(block string) (string, error) {
	var res struct {
		SessionID string `json:"session_id"`
	}
	err := call(block, "session.view", map[string]any{}, &res)
	if err == nil && res.SessionID == "" {
		err = errors.New("Rex named no session")
	}
	return res.SessionID, err
}

// putAfter places block, which may be out of the window, to the right of anchor.
func putAfter(block, anchor string) error {
	s, err := sessionOf(anchor)
	if err != nil {
		return err
	}
	return call(anchor, "session.move_block", map[string]any{
		"session_id": s, "block_id": block, "anchor_block_id": anchor, "side": "after",
	}, nil)
}

// swapIn puts block in the place of pane, and takes pane out of the window.
func swapIn(block, pane string) error {
	if err := putAfter(block, pane); err != nil {
		return err
	}
	s, err := sessionOf(pane)
	if err != nil {
		return err
	}
	return call(pane, "session.detach_block", map[string]any{"session_id": s, "block_id": pane}, nil)
}

// openInPlaceOf starts cmd in a new pane in the place of pane, under `rextree
// hold`, and focuses it. It returns the new pane.
func openInPlaceOf(pane string, cmd []string, dir, label string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	s, err := sessionOf(pane)
	if err != nil {
		return "", err
	}
	run := append([]string{self, "hold", "--back-to", pane, "--"}, cmd...)
	opts := map[string]any{"command": run}
	if dir != "" {
		opts["cwd"] = dir
	}
	var res struct {
		BlockID string `json:"block_id"`
	}
	if err := call(pane, "session.new_block", map[string]any{
		"session_id": s, "flavor": shellFlavor, "label": label, "options": opts,
	}, &res); err != nil {
		return "", err
	}
	if err := swapIn(res.BlockID, pane); err != nil {
		call(pane, "block.close", map[string]any{"session_id": s, "block_id": res.BlockID}, nil)
		return "", err
	}
	rex("focus", res.BlockID)
	return res.BlockID, nil
}

// restore brings pane back into the window if it is out of it: beside self
// when self is in the window, else beside the focused pane.
func restore(pane, self string) {
	if placement(pane) != "detached" {
		return
	}
	anchor := self
	if placement(self) != "placed" {
		anchor = focusedBlock(pane)
	}
	if anchor != "" && putAfter(pane, anchor) == nil {
		rex("focus", pane)
	}
}

// focusedBlock returns the focused pane of the active window in the session
// that holds block.
func focusedBlock(block string) string {
	var v struct {
		Active  string `json:"active_window_id"`
		Windows []struct {
			ID      string `json:"window_id"`
			Focused string `json:"focused_block_id"`
		} `json:"windows"`
	}
	if call(block, "session.view", map[string]any{}, &v) != nil {
		return ""
	}
	for _, w := range v.Windows {
		if w.ID == v.Active && w.Focused != "" && placement(w.Focused) == "placed" {
			return w.Focused
		}
	}
	return ""
}

// holdCmd runs a command in this pane and, when it ends, gives the pane it
// stands in for (--back-to) its place again.
func holdCmd(args []string) error {
	if len(args) < 3 || args[0] != "--back-to" {
		return fmt.Errorf("usage: rextree hold --back-to BLOCK -- COMMAND...")
	}
	pane, cmdArgs := args[1], args[2:]
	if cmdArgs[0] == "--" {
		cmdArgs = cmdArgs[1:]
	}
	if len(cmdArgs) == 0 {
		return fmt.Errorf("usage: rextree hold --back-to BLOCK -- COMMAND...")
	}
	self := os.Getenv("REX_BLOCK")
	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "REXTREE_BACK_TO="+pane)
	if bin, err := os.Executable(); err == nil {
		cmd.Env = append(cmd.Env, "REXTREE_BIN="+bin)
	}
	// The terminal sends Ctrl-C to the command; a closed pane ends both.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	go func() {
		for s := range sig {
			if s != os.Interrupt {
				restore(pane, self)
				os.Exit(0)
			}
		}
	}()
	err := cmd.Run()
	restore(pane, self)
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return err
		}
	}
	return nil
}

// backCmd gives the pane that this one stands in for its place again, and
// takes this pane out of the window, still running. nvim runs it on Esc Esc.
func backCmd() error {
	pane, self := os.Getenv("REXTREE_BACK_TO"), os.Getenv("REX_BLOCK")
	if pane == "" || self == "" {
		return fmt.Errorf("rextree back runs inside a file that rextree opened")
	}
	if err := swapIn(pane, self); err != nil {
		return err
	}
	_, err := rex("focus", pane)
	return err
}

// --- nvim ---

// nvimPane is the nvim the tree opens files in. It stays running, out of the
// window, after Esc Esc, so its buffers wait for the next file.
type nvimPane struct {
	bin   string
	block string
	sock  string
}

// nvimSetup maps Esc Esc, in a file's window, to give the pane back.
const nvimSetup = `lua vim.keymap.set("n", "<Esc><Esc>", function() ` +
	`if vim.bo.buftype == "" then vim.fn.jobstart({ vim.env.REXTREE_BIN, "back" }) end ` +
	`end, { desc = "rextree: back to Claude" })`

func isNvim(cmd []string) bool {
	return len(cmd) > 0 && filepath.Base(cmd[0]) == "nvim"
}

// openNvim shows path in the tree's nvim, in the place of pane: the nvim out
// of the window comes back, or a new one starts.
func (a *app) openNvim(ed []string, pane, path string) error {
	if n := a.nvim; n != nil {
		switch placement(n.block) {
		case "detached":
			if placement(pane) != "placed" {
				break
			}
			if err := swapIn(n.block, pane); err != nil {
				return err
			}
			fallthrough
		case "placed":
			if err := exec.Command(n.bin, "--server", n.sock, "--remote", path).Run(); err != nil {
				return err
			}
			_, err := rex("focus", n.block)
			return err
		}
		a.nvim = nil
	}
	sock := filepath.Join(os.TempDir(), fmt.Sprintf("rextree-nvim-%d-%d.sock", os.Getpid(), a.nvimN))
	a.nvimN++
	os.Remove(sock)
	cmd := append(append([]string{}, ed...), "--listen", sock, "-c", nvimSetup, path)
	block, err := openInPlaceOf(pane, cmd, filepath.Dir(path), "nvim")
	if err != nil {
		return err
	}
	a.nvim = &nvimPane{bin: ed[0], block: block, sock: sock}
	return nil
}

// closeNvim runs when the tree closes: an nvim out of the window quits when
// it has nothing to lose, or comes back beside the tree.
func (a *app) closeNvim() {
	n := a.nvim
	if n == nil || placement(n.block) != "detached" {
		return
	}
	out, err := exec.Command(n.bin, "--server", n.sock, "--remote-expr",
		`luaeval("#vim.tbl_filter(function(b) return vim.bo[b].modified end, vim.api.nvim_list_bufs())")`).Output()
	if err == nil && strings.TrimSpace(string(out)) == "0" {
		exec.Command(n.bin, "--server", n.sock, "--remote-send", "<C-\\><C-N>:qa<CR>").Run()
		return
	}
	if self := os.Getenv("REX_BLOCK"); self != "" {
		putAfter(n.block, self)
	}
}
