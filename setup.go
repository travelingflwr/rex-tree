package main

// `rextree setup codex` adds rextree's SessionStart hook to Codex's
// hooks.json, so the tree opens beside each Codex session in Rex, as the
// Claude Code plugin does for Claude. `--remove` takes it out again.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// codexHookCmd is the hook. Codex runs hooks from its app server, whose
// PATH may not have rextree's folder, so it names this rextree, found the
// way a shell finds it (Homebrew's link outlives upgrades), and does
// nothing once it's gone.
func codexHookCmd() string {
	p, err := exec.LookPath("rextree")
	if err != nil {
		p, _ = os.Executable()
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	q := "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
	return "[ -x " + q + " ] && " + q + " hook codex || true"
}

func setupCmd(args []string) error {
	if len(args) == 0 || args[0] != "codex" {
		return fmt.Errorf("usage: rextree setup codex [--remove]\n\nClaude Code uses the plugin instead; see the README")
	}
	remove := len(args) > 1 && args[1] == "--remove"
	path := filepath.Join(codexHome(), "hooks.json")
	var doc map[string]any
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("%s isn't JSON I can read, so I left it alone: %v", path, err)
		}
	case os.IsNotExist(err):
		doc = map[string]any{}
	default:
		return err
	}
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	starts, _ := hooks["SessionStart"].([]any)

	// Drop ours, then add it back unless removing.
	cmd := codexHookCmd()
	var kept []any
	had, same := false, false
	for _, g := range starts {
		if c := rextreeHook(g); c != "" {
			had, same = true, same || c == cmd
			continue
		}
		kept = append(kept, g)
	}
	if !remove {
		if same && len(kept) == len(starts)-1 {
			fmt.Println("Codex already opens the tree; nothing to change.")
			return nil
		}
		kept = append(kept, map[string]any{
			"hooks": []any{map[string]any{"type": "command", "command": cmd, "timeout": 10}},
		})
	} else if !had {
		fmt.Println("Codex's hooks don't have rextree; nothing to change.")
		return nil
	}
	if len(kept) == 0 {
		delete(hooks, "SessionStart")
	} else {
		hooks["SessionStart"] = kept
	}
	doc["hooks"] = hooks

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if data != nil {
		os.WriteFile(path+".bak", data, 0o644)
	}
	tmp := path + ".rextree"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if remove {
		fmt.Println("Removed rextree's hook from", path)
	} else {
		fmt.Println("Added rextree's SessionStart hook to", path)
		fmt.Println("Codex asks you to trust a new hook: open /hooks in Codex to review it.")
	}
	return nil
}

// rextreeHook is the command of a SessionStart group that runs rextree's
// hook, or "".
func rextreeHook(g any) string {
	m, _ := g.(map[string]any)
	hs, _ := m["hooks"].([]any)
	for _, h := range hs {
		hm, _ := h.(map[string]any)
		if c, _ := hm["command"].(string); strings.Contains(c, "rextree") && strings.Contains(c, "hook codex") {
			return c
		}
	}
	return ""
}
