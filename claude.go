package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// claudeHome is Claude Code's folder: $CLAUDE_CONFIG_DIR or ~/.claude.
func claudeHome() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

// session is what ~/.claude/sessions/<pid>.json says about a running
// Claude Code. The file follows the process: /clear and /resume change the
// session ID in it.
type session struct {
	PID       int
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Kind      string `json:"kind"`
	Entry     string `json:"entrypoint"` // "cli", or "sdk-ts" and the like
}

// viaSDK is true when a program drives this Claude Code, so there's no
// prompt of its own to type into.
func (s session) viaSDK() bool { return strings.HasPrefix(s.Entry, "sdk") }

func readSession(pid int) (session, bool) {
	data, err := os.ReadFile(filepath.Join(claudeHome(), "sessions", strconv.Itoa(pid)+".json"))
	if err != nil {
		return session{}, false
	}
	var s session
	if json.Unmarshal(data, &s) != nil || s.SessionID == "" {
		return session{}, false
	}
	s.PID = pid
	return s, true
}

// sessionUnder is the Claude Code that pid is, or else the nearest one it
// started: agentpad's text chat runs Claude Code through a helper.
func sessionUnder(pid int) (session, bool) {
	if s, ok := readSession(pid); ok {
		return s, true
	}
	if pid <= 1 {
		return session{}, false
	}
	return nearestSession(pid, children(), readSession)
}

func nearestSession(pid int, kids map[int][]int, read func(int) (session, bool)) (session, bool) {
	seen := map[int]bool{pid: true}
	for next := []int{pid}; len(next) > 0; {
		p := next[0]
		next = next[1:]
		for _, k := range kids[p] {
			if seen[k] {
				continue
			}
			seen[k] = true
			if s, ok := read(k); ok && (s.Kind == "" || s.Kind == "interactive") {
				return s, true
			}
			next = append(next, k)
		}
	}
	return session{}, false
}

// findClaude walks up from pid to the nearest Claude Code process.
func findClaude(pid int) (session, bool) {
	for i := 0; i < 64 && pid > 1; i++ {
		if s, ok := readSession(pid); ok {
			return s, true
		}
		pid = parentOf(pid)
	}
	return session{}, false
}

// claudeInBlock finds the interactive Claude Code running in a Rex pane, for
// when rextree is started by Rex (the command palette) instead of by Claude.
func claudeInBlock(block string) (session, bool) {
	files, _ := filepath.Glob(filepath.Join(claudeHome(), "sessions", "*.json"))
	for _, f := range files {
		pid, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".json"))
		if err != nil || !alive(pid) {
			continue
		}
		s, ok := readSession(pid)
		if !ok || (s.Kind != "" && s.Kind != "interactive") {
			continue
		}
		if envOf(pid, "REX_BLOCK") == block {
			return s, true
		}
	}
	return session{}, false
}

// transcripts returns the session's transcript and its subagents' ones.
func (s session) transcripts() []string {
	projects := filepath.Join(claudeHome(), "projects")
	slug := []rune(s.Cwd)
	for i, c := range slug {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			slug[i] = '-'
		}
	}
	main := filepath.Join(projects, string(slug), s.SessionID+".jsonl")
	if _, err := os.Stat(main); err != nil {
		found, _ := filepath.Glob(filepath.Join(projects, "*", s.SessionID+".jsonl"))
		if len(found) == 0 {
			return nil
		}
		main = found[0]
	}
	subs, _ := filepath.Glob(filepath.Join(strings.TrimSuffix(main, ".jsonl"), "subagents", "*.jsonl"))
	return append([]string{main}, subs...)
}

// What Claude did to a file.
type kind int

const (
	kRead kind = iota + 1
	kSearch
	kWrite
)

type event struct {
	path string
	kind kind
	tool string
	at   time.Time
}

// tail reads a growing file a line at a time.
type tail struct {
	path string
	off  int64
	rest []byte
	gone bool // the file isn't there: /cd moves a transcript to its new folder
}

// maxBacklog is how much of a long transcript is read when the tree opens.
const maxBacklog = 8 << 20

func (t *tail) lines() [][]byte {
	f, err := os.Open(t.path)
	if err != nil {
		t.gone = os.IsNotExist(err)
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	size := st.Size()
	if size < t.off {
		t.off, t.rest = 0, nil
	}
	skipFirst := false
	if t.off == 0 && size > maxBacklog {
		t.off, skipFirst = size-maxBacklog, true
	}
	if size == t.off {
		return nil
	}
	buf := make([]byte, size-t.off)
	n, _ := io.ReadFull(io.NewSectionReader(f, t.off, size-t.off), buf)
	t.off += int64(n)
	data := append(t.rest, buf[:n]...)
	cut := bytes.LastIndexByte(data, '\n')
	if cut < 0 {
		t.rest = data
		return nil
	}
	t.rest = append([]byte(nil), data[cut+1:]...)
	lines := bytes.Split(data[:cut], []byte("\n"))
	if skipFirst && len(lines) > 0 {
		lines = lines[1:]
	}
	return lines
}

// lineCwd is the folder a transcript line says Claude was in. moved is true
// for the line /cd writes, {"type":"relocated","relocatedCwd":...}.
func lineCwd(line []byte) (dir string, moved bool) {
	if !bytes.Contains(line, []byte(`"cwd":"`)) && !bytes.Contains(line, []byte(`"relocatedCwd":"`)) {
		return "", false
	}
	var v struct {
		Type      string `json:"type"`
		Cwd       string `json:"cwd"`
		Relocated string `json:"relocatedCwd"`
	}
	if json.Unmarshal(line, &v) != nil {
		return "", false
	}
	if v.Type == "relocated" && v.Relocated != "" {
		return v.Relocated, true
	}
	return v.Cwd, false
}

// toolEvents returns the files a transcript line's tool calls touch.
func toolEvents(line []byte) []event {
	if !bytes.Contains(line, []byte(`"tool_use"`)) {
		return nil
	}
	var v struct {
		Timestamp time.Time `json:"timestamp"`
		Cwd       string    `json:"cwd"`
		Message   struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &v) != nil {
		return nil
	}
	var items []struct {
		Type  string `json:"type"`
		Name  string `json:"name"`
		Input struct {
			FilePath     string `json:"file_path"`
			NotebookPath string `json:"notebook_path"`
			Path         string `json:"path"`
			Command      string `json:"command"`
		} `json:"input"`
	}
	if json.Unmarshal(v.Message.Content, &items) != nil {
		return nil
	}
	at := v.Timestamp
	if at.IsZero() {
		at = time.Now()
	}
	var out []event
	add := func(p string, k kind, tool string) {
		if p = absPath(p, v.Cwd); p != "" {
			out = append(out, event{p, k, tool, at})
		}
	}
	for _, it := range items {
		if it.Type != "tool_use" {
			continue
		}
		in := it.Input
		switch it.Name {
		case "Read", "NotebookRead":
			add(in.FilePath+in.NotebookPath, kRead, it.Name)
		case "Edit", "MultiEdit", "Write", "NotebookEdit":
			add(in.FilePath+in.NotebookPath, kWrite, it.Name)
		case "Glob", "Grep", "LS":
			p := in.Path
			if p == "" {
				p = v.Cwd
			}
			add(p, kSearch, it.Name)
		case "Bash":
			for _, w := range bashPaths(in.Command) {
				k := kRead
				if w.write {
					k = kWrite
				}
				add(w.path, k, "Bash")
			}
		}
	}
	return out
}

type bashWord struct {
	path  string
	write bool
}

// bashPaths guesses the paths a shell command names: words with a slash or
// a dot that aren't flags, variables or patterns. A word after > or >> or
// tee, or the file of sed -i, counts as a write. Callers keep only the
// paths that exist.
func bashPaths(cmd string) []bashWord {
	cmd = strings.NewReplacer("\\\n", " ", ";", " ; ", "|", " | ", "&&", " && ", "(", " ", ")", " ", "`", " ").Replace(cmd)
	var out []bashWord
	writeNext, inSed, sedInPlace := false, false, false
	for _, w := range strings.Fields(cmd) {
		w = strings.Trim(w, `"'`)
		switch {
		case w == ">" || w == ">>" || w == "tee":
			writeNext = true
			continue
		case strings.HasPrefix(w, ">"):
			w, writeNext = strings.TrimLeft(w, ">"), true
		case w == "sed" || w == "gsed":
			inSed = true
			continue
		case inSed && strings.HasPrefix(w, "-i"):
			sedInPlace = true
			continue
		case w == ";" || w == "|" || w == "&&":
			writeNext, inSed, sedInPlace = false, false, false
			continue
		}
		if strings.HasPrefix(w, "-") {
			continue // a flag, as in tee -a FILE
		}
		if w == "" || strings.ContainsAny(w, "$*?=[]{}<") || !strings.ContainsAny(w, "/.") ||
			strings.Contains(w, "...") || w == "." || w == ".." || strings.Contains(w, "://") {
			writeNext = false
			continue
		}
		out = append(out, bashWord{w, writeNext || sedInPlace})
		writeNext = false
	}
	return out
}

// absPath makes p absolute against dir, expanding ~.
func absPath(p, dir string) string {
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, p[1:])
	}
	if !filepath.IsAbs(p) {
		if dir == "" {
			return ""
		}
		p = filepath.Join(dir, p)
	}
	return filepath.Clean(p)
}
