package main

// The nvim the tree opens files in. It takes Claude's place, stays running
// out of the window after Esc Esc so its buffers wait for the next file, and
// tells the tree which file it shows and when it saves one.

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type nvimPane struct {
	bin    string
	block  string
	sock   string
	follow string    // nvim writes the file it shows here
	seen   time.Time // when the tree last read follow
}

// nvimLua sets nvim up for the tree. %q is the file to tell the tree on.
const nvimLua = `-- rextree: nvim beside a Claude Code pane in Rex.
local follow = %q
local function note(kind)
  local name = vim.api.nvim_buf_get_name(0)
  if vim.bo.buftype ~= "" or name == "" then return end
  local f = io.open(follow, "w")
  if f then f:write(kind, "\t", name, "\n") f:close() end
end
local group = vim.api.nvim_create_augroup("rextree", { clear = true })
vim.api.nvim_create_autocmd("BufEnter", { group = group, callback = function() note("buf") end })
vim.api.nvim_create_autocmd("BufWritePost", { group = group, callback = function() note("wrote") end })
-- Claude edits files while nvim waits out of the window: reload them.
vim.o.autoread = true
vim.api.nvim_create_autocmd({ "FocusGained", "BufEnter" }, { group = group, command = "silent! checktime" })

local function rextree(...)
  vim.fn.jobstart({ vim.env.REXTREE_BIN, ... }, { detach = true })
end
-- Esc Esc, in a file's window, gives Claude its place again.
vim.keymap.set("n", "<Esc><Esc>", function()
  if vim.bo.buftype == "" then rextree("back") end
end, { desc = "rextree: back to Claude" })
-- :Claude puts @file in Claude's prompt, with the lines of a range, and
-- goes to Claude.
-- :Agent does the same for any agent, such as Codex.
local function mention(o)
  local name = vim.api.nvim_buf_get_name(0)
  if name == "" then return end
  local args = { "mention", vim.fn.fnamemodify(name, ":.") }
  if o.range > 0 then table.insert(args, o.line1 .. "-" .. o.line2) end
  rextree(unpack(args))
end
vim.api.nvim_create_user_command("Claude", mention, { range = true, desc = "rextree: mention this file in Claude's prompt" })
vim.api.nvim_create_user_command("Agent", mention, { range = true, desc = "rextree: mention this file in the agent's prompt" })
note("buf")
`

func isNvim(cmd []string) bool {
	return len(cmd) > 0 && filepath.Base(cmd[0]) == "nvim"
}

// openNvim shows path in the tree's nvim, in the place of pane: the nvim out
// of the window comes back, or a new one starts. then, if set, is an Ex
// command to run after it opens the file, in a tab of its own when nvim was
// already running.
func (a *app) openNvim(ed []string, pane, path, then string) error {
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
			ex := "drop " + vimEscape(path)
			if then != "" {
				ex = "tabedit " + vimEscape(path) + " | " + then
			}
			if err := n.ex("checktime | " + ex); err != nil {
				return err
			}
			_, err := rex("focus", n.block)
			return err
		}
		a.nvim = nil
	}
	dir := filepath.Join(os.TempDir(), "rextree")
	os.MkdirAll(dir, 0o700)
	base := filepath.Join(dir, fmt.Sprintf("nvim-%d-%d", os.Getpid(), a.nvimN))
	a.nvimN++
	n := &nvimPane{bin: ed[0], sock: base + ".sock", follow: base + ".follow"}
	setup := base + ".lua"
	if err := os.WriteFile(setup, []byte(fmt.Sprintf(nvimLua, n.follow)), 0o600); err != nil {
		return err
	}
	os.Remove(n.sock)
	cmd := append(append([]string{}, ed...), "--listen", n.sock, "-c", "luafile "+vimEscape(setup))
	cmd = append(cmd, path)
	if then != "" {
		cmd = append(cmd, "-c", then)
	}
	block, err := openInPlaceOf(pane, cmd, a.rootDir, "nvim")
	if err != nil {
		return err
	}
	n.block = block
	a.nvim = n
	return nil
}

// ex runs an Ex command in nvim.
func (n *nvimPane) ex(cmd string) error {
	expr := "execute(" + vimString(cmd) + ")"
	out, err := exec.Command(n.bin, "--server", n.sock, "--remote-expr", expr).CombinedOutput()
	if err != nil {
		return fmt.Errorf("nvim: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// followNvim reads what nvim last told the tree: the file it shows, which
// the tree selects, and saves, which refresh git status.
func (a *app) followNvim() {
	n := a.nvim
	if n == nil {
		return
	}
	st, err := os.Stat(n.follow)
	if err != nil || !st.ModTime().After(n.seen) {
		return
	}
	n.seen = st.ModTime()
	f, err := os.Open(n.follow)
	if err != nil {
		return
	}
	defer f.Close()
	line, _ := bufio.NewReader(f).ReadString('\n')
	kind, path, ok := strings.Cut(strings.TrimSpace(line), "\t")
	if !ok {
		return
	}
	if kind == "wrote" {
		a.gitDue = time.Now().Add(200 * time.Millisecond)
	}
	if path != a.active {
		a.active = path
		if node := a.root.find(path, true); node != nil {
			a.selectNode(node)
		}
	}
	a.needsDraw = true
}

// toggleEditor swaps Claude and the tree's nvim, whichever is out of the
// window comes back. The focus stays in the tree.
func (a *app) toggleEditor() {
	n := a.nvim
	if n == nil || a.claudeBlock == "" {
		a.say("No editor open: Enter opens a file")
		return
	}
	switch {
	case placement(n.block) == "placed" && placement(a.claudeBlock) == "detached":
		if err := swapIn(a.claudeBlock, n.block); err != nil {
			a.say(err.Error())
			return
		}
		a.say(a.hostName())
	case placement(n.block) == "detached" && placement(a.claudeBlock) == "placed":
		if err := swapIn(n.block, a.claudeBlock); err != nil {
			a.say(err.Error())
			return
		}
		n.ex("checktime")
		a.say("nvim")
	default:
		a.say("Nothing to swap")
	}
}

// diff shows the file's changes against git HEAD in nvim, side by side, in a
// tab of its own.
func (a *app) diff(node *node) {
	if node == nil || node.dir {
		return
	}
	ed := editor()
	pane := a.swapPane()
	if !isNvim(ed) || pane == "" {
		a.say("The diff opens in nvim, in " + a.hostName() + "'s place")
		return
	}
	if a.git.top == "" {
		a.say("Not in a git repository")
		return
	}
	rel, err := filepath.Rel(a.git.top, node.path)
	if err != nil {
		return
	}
	head, err := exec.Command("git", "-C", a.git.top, "show", "HEAD:"+filepath.ToSlash(rel)).Output()
	if err != nil {
		a.say(node.name + " isn't in HEAD: it's new")
		return
	}
	dir, err := os.MkdirTemp("", "rextree-head-")
	if err != nil {
		a.say(err.Error())
		return
	}
	old := filepath.Join(dir, "HEAD:"+node.name)
	if err := os.WriteFile(old, head, 0o400); err != nil {
		a.say(err.Error())
		return
	}
	then := "vert leftabove diffsplit " + vimEscape(old) +
		" | setlocal readonly nomodifiable bufhidden=wipe | wincmd p"
	if err := a.openNvim(ed, pane, node.path, then); err != nil {
		a.say(err.Error())
		return
	}
	a.say("HEAD on the left, your file on the right")
}

// mentionCmd puts @file, with lines if given, in the prompt of the Claude
// that nvim stands in for, and gives Claude its place. nvim's :Claude runs it.
func mentionCmd(args []string) error {
	pane := os.Getenv("REXTREE_BACK_TO")
	if pane == "" || len(args) == 0 {
		return fmt.Errorf("usage, from a file rextree opened: rextree mention FILE [FIRST-LAST]")
	}
	rel := args[0]
	if strings.ContainsAny(rel, " \t") {
		rel = `"` + rel + `"`
	}
	text := "@" + rel + " "
	if len(args) > 1 {
		if a, b, ok := strings.Cut(args[1], "-"); ok && a == b {
			text += "(line " + a + ") "
		} else {
			text += "(lines " + args[1] + ") "
		}
	}
	if _, err := rex("send", "-b", pane, text); err != nil {
		return err
	}
	return backCmd()
}

// closeNvim runs when the tree closes: an nvim out of the window quits when
// it has nothing to lose, or comes back beside the tree.
func (a *app) closeNvim() {
	n := a.nvim
	if n == nil {
		return
	}
	defer func() {
		os.Remove(n.follow)
		os.Remove(strings.TrimSuffix(n.follow, ".follow") + ".lua")
	}()
	if placement(n.block) != "detached" {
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

// vimEscape escapes a file name for an Ex command.
func vimEscape(p string) string {
	var b strings.Builder
	for _, r := range p {
		if strings.ContainsRune(" \t\\|\"%#`$*?[{", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// vimString quotes s as a Vim script string.
func vimString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
