package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// appRex is where the Rex app on a Mac keeps its command-line tool.
const appRex = "Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"

// rexBin returns the rex command: $REXTREE_REX, rex on PATH, or the one
// inside the Rex app.
func rexBin() string {
	if b := os.Getenv("REXTREE_REX"); b != "" {
		return b
	}
	if b, err := exec.LookPath("rex"); err == nil {
		return b
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, appRex)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "rex"
}

// rex runs a rex command and returns its output, or its message as the error.
func rex(args ...string) ([]byte, error) {
	out, err := exec.Command(rexBin(), args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New(msg)
	}
	return out, nil
}

// blockAlive reports whether Rex still has a block.
func blockAlive(block string) bool {
	if block == "" {
		return false
	}
	body, _ := json.Marshal(map[string]string{"block_id": block})
	_, err := rex("api", "call", "-s", block, "session.describe_block", string(body))
	return err == nil
}

// float runs a command in a floating Rex window over the tab that holds
// anchor, the way rdxt opens documents. It closes when the command exits.
func float(anchor string, cmd []string, dir, label string) error {
	opts := map[string]any{"command": cmd}
	if dir != "" {
		opts["cwd"] = dir
	}
	body, _ := json.Marshal(map[string]any{
		"bounds": []float64{0.08, 0.06, 0.84, 0.88},
		"focus":  true,
		"layout": map[string]any{"block": map[string]any{
			"flavor": "com.superlogical.terminal.shell", "label": label, "options": opts,
		}},
	})
	_, err := rex("api", "call", "-s", anchor, "session.new_layer", string(body))
	return err
}
