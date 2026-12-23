package main

// `rextree doctor` checks what the tree needs and what makes it better, and
// says how to fix each thing that's missing. --json prints the same, for
// scripts and agents.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/term"
)

type check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, fail, info
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

func doctorCmd(args []string) error {
	asJSON := len(args) > 0 && args[0] == "--json"
	adoptRexEnv()
	checks := runChecks()
	self, _ := os.Executable()
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		enc.Encode(map[string]any{"version": version, "path": self, "platform": runtime.GOOS, "checks": checks})
	} else {
		color := term.IsTerminal(int(os.Stdout.Fd()))
		fmt.Printf("rextree %s (%s) %s\n", version, runtime.GOOS, shortHome(self))
		for _, c := range checks {
			mark := map[string]string{"ok": "✓", "warn": "!", "fail": "✗", "info": "·"}[c.Status]
			dim, end := "", ""
			if color {
				mark = map[string]string{"ok": "\x1b[32m", "warn": "\x1b[33m", "fail": "\x1b[31m", "info": "\x1b[2m"}[c.Status] + mark + "\x1b[0m"
				dim, end = "\x1b[2m", "\x1b[0m"
			}
			fmt.Printf("  %s %-9s %s\n", mark, c.Name, c.Detail)
			if c.Fix != "" {
				fmt.Printf("    %-9s %s→ %s%s\n", "", dim, c.Fix, end)
			}
		}
	}
	good := true
	for _, c := range checks {
		if c.Status == "fail" {
			os.Exit(1)
		}
		good = good && c.Status != "warn"
	}
	if good && !asJSON && eggsOn() {
		fmt.Println("  All good. These go to eleven.")
	}
	return nil
}

func runChecks() []check {
	var cs []check
	add := func(name, status, detail, fix string) { cs = append(cs, check{name, status, detail, fix}) }
	home, _ := os.UserHomeDir()

	// Rex, and a pane in it.
	rb := rexBin()
	out, err := exec.Command(rb, "version").Output()
	rexOK := err == nil
	if rexOK {
		add("rex", "ok", strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0]), "")
	} else {
		add("rex", "fail", "no rex command", "install Rex from https://www.superlogical.com/rex, or set REXTREE_REX")
	}
	if b := os.Getenv("REX_BLOCK"); b != "" {
		add("pane", "ok", "REX_BLOCK="+b, "")
	} else {
		add("pane", "warn", "not in a Rex pane (no REX_BLOCK)", "run rextree from a pane in Rex")
	}

	// The palette actions, from rex/rextree.lua.
	if rexOK {
		acts, err := exec.Command(rb, "actions").Output()
		switch {
		case err != nil:
			add("palette", "warn", "couldn't list Rex's actions", "is the Rex server running?")
		case !strings.Contains(string(acts), "rextree_open"):
			add("palette", "warn", "Open File Tree isn't in the palette, and the menu draws in the tree",
				"install with --palette, or see Use > On the left in the README")
		case !strings.Contains(string(acts), pickAction):
			add("palette", "warn", "Open File Tree is in the palette, but the menu draws in the tree: rextree.lua is older than this rextree",
				"copy the new rex/rextree.lua to ~/.config/rex/, then rex config reload")
		default:
			add("palette", "ok", "Open File Tree and the menu (rextree_pick) are loaded", "")
		}
	}

	// What opens the tree.
	if os.Getenv("REXTREE_AUTO") == "0" {
		add("auto", "warn", "REXTREE_AUTO=0: the hooks won't open the tree", "unset REXTREE_AUTO")
	}
	if _, err := exec.LookPath("claude"); err == nil {
		if claudePlugin(home) {
			add("claude", "ok", "the plugin opens the tree with each session", "")
		} else {
			add("claude", "warn", "no plugin: open the tree with ! rextree open",
				"claude plugin marketplace add travelingflwr/rex-tree && claude plugin install rextree@rex-tree")
		}
	}
	if _, err := exec.LookPath("codex"); err == nil {
		if codexHooked() {
			add("codex", "ok", "the hook opens the tree after your first message", "")
		} else {
			add("codex", "warn", "no hook: open the tree with ! rextree open", "rextree setup codex")
		}
	}
	if rc := shellRC(home); rc != "" {
		add("restart", "ok", "trees come back after Rex restarts ("+shortHome(rc)+")", "")
	} else {
		add("restart", "warn", "after Rex restarts, a tree's pane comes back as a plain shell",
			`add to `+rcHint(home)+`: eval "$(rextree init zsh)"   (or bash, in ~/.bashrc)`)
	}

	// Where files open.
	if p, err := exec.LookPath("rdxt"); err == nil {
		v, _ := exec.Command(p, "--version").Output()
		ver := regexp.MustCompile(`\d+\.\d+\.\d+`).FindString(string(v))
		if ver != "" && versionLess(ver, "0.5.0") {
			add("rdxt", "warn", "rdxt "+ver+": Markdown opens in a floating window", "rdxt v0.5.0 or later opens it in Claude's place")
		} else {
			add("rdxt", "ok", strings.TrimSpace(strings.SplitN(string(v), "\n", 2)[0])+": Markdown opens in Claude's place", "")
		}
	} else {
		add("rdxt", "info", "no rdxt: Markdown opens in $EDITOR", "https://github.com/travelingflwr/rex-doc")
	}
	ed := editor()
	if p, err := exec.LookPath(ed[0]); err == nil {
		extra := ""
		if isNvim(ed) {
			extra = ": nvim, with Esc Esc, :Claude and d"
		}
		add("editor", "ok", shortHome(p)+extra, "")
	} else {
		add("editor", "fail", "$EDITOR is "+ed[0]+", which isn't on PATH", "set $EDITOR or $VISUAL to an editor you have")
	}
	if _, err := exec.LookPath("git"); err == nil {
		add("git", "ok", "git status in the tree", "")
	} else {
		add("git", "warn", "no git: no status or diffs", "install git")
	}
	if runtime.GOOS == "darwin" {
		if _, err := exec.LookPath("qlmanage"); err == nil {
			add("preview", "ok", "space: text in bat, the rest in Quick Look", "")
		} else {
			add("preview", "warn", "no qlmanage: space opens the default app", "")
		}
	}

	// Settings.
	var set []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "REXTREE_") {
			set = append(set, kv)
		}
	}
	if len(set) > 0 {
		add("settings", "info", strings.Join(set, " "), "")
	}
	return cs
}

// claudePlugin is true when the rextree plugin is installed and on.
func claudePlugin(home string) bool {
	var inst struct {
		Plugins map[string]any `json:"plugins"`
	}
	data, err := os.ReadFile(filepath.Join(claudeHome(), "plugins", "installed_plugins.json"))
	if err != nil || json.Unmarshal(data, &inst) != nil {
		return false
	}
	if _, ok := inst.Plugins["rextree@rex-tree"]; !ok {
		return false
	}
	var settings struct {
		Enabled map[string]bool `json:"enabledPlugins"`
	}
	if data, err := os.ReadFile(filepath.Join(claudeHome(), "settings.json")); err == nil && json.Unmarshal(data, &settings) == nil {
		if on, ok := settings.Enabled["rextree@rex-tree"]; ok {
			return on
		}
	}
	return true
}

// codexHooked is true when Codex's hooks.json runs rextree's hook.
func codexHooked() bool {
	var doc struct {
		Hooks map[string][]any `json:"hooks"`
	}
	data, err := os.ReadFile(filepath.Join(codexHome(), "hooks.json"))
	if err != nil || json.Unmarshal(data, &doc) != nil {
		return false
	}
	for _, g := range doc.Hooks["SessionStart"] {
		if rextreeHook(g) != "" {
			return true
		}
	}
	return false
}

// shellRC is the shell startup file that loads `rextree init`, or "".
func shellRC(home string) string {
	zdot := os.Getenv("ZDOTDIR")
	if zdot == "" {
		zdot = home
	}
	for _, p := range []string{filepath.Join(zdot, ".zshrc"), filepath.Join(home, ".bashrc"), filepath.Join(home, ".bash_profile")} {
		if data, err := os.ReadFile(p); err == nil && strings.Contains(string(data), "rextree init") {
			return p
		}
	}
	return ""
}

// rcHint names the zsh startup file zsh reads here: $ZDOTDIR/.zshrc when
// ZDOTDIR is set, which ~/.zshrc is not then.
func rcHint(home string) string {
	if z := os.Getenv("ZDOTDIR"); z != "" {
		return shortHome(filepath.Join(z, ".zshrc"))
	}
	return "~/.zshrc"
}

// versionLess compares dotted versions: 0.4.9 < 0.5.0.
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x < y
		}
	}
	return len(pa) < len(pb)
}
