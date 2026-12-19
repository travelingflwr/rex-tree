package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestToolEvents(t *testing.T) {
	line := []byte(`{"type":"assistant","timestamp":"2026-11-28T10:00:00Z","cwd":"/repo","message":{"content":[` +
		`{"type":"text","text":"hi"},` +
		`{"type":"tool_use","name":"Edit","input":{"file_path":"/repo/a.go"}},` +
		`{"type":"tool_use","name":"Read","input":{"file_path":"b.go"}},` +
		`{"type":"tool_use","name":"Grep","input":{"pattern":"x"}},` +
		`{"type":"tool_use","name":"Bash","input":{"command":"cat docs/x.md | grep y > out.txt"}}]}}`)
	var got []string
	for _, ev := range toolEvents(line) {
		got = append(got, ev.tool+" "+ev.path+" "+[]string{"", "read", "search", "write"}[ev.kind])
	}
	want := []string{
		"Edit /repo/a.go write",
		"Read /repo/b.go read",
		"Grep /repo search",
		"Bash /repo/docs/x.md read",
		"Bash /repo/out.txt write",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("toolEvents:\n got %q\nwant %q", got, want)
	}
	if toolEvents([]byte(`{"type":"user","message":{"content":"plain"}}`)) != nil {
		t.Fatal("a line without tool calls gave events")
	}
}

func TestBashPaths(t *testing.T) {
	cases := map[string][]bashWord{
		`sed -i '' 's/a/b/' LICENSE.txt`:           {{"s/a/b/", true}, {"LICENSE.txt", true}}, // the sed script goes: it isn't a file
		`go test ./... && git status`:              nil,
		`ls -la ~/Projects/x; echo $HOME/y`:        {{"~/Projects/x", false}},
		`curl https://example.com/a.json`:          nil,
		`echo hi >notes/today.md`:                  {{"notes/today.md", true}},
		`printf x | tee -a log/run.log >/dev/null`: {{"log/run.log", true}, {"/dev/null", true}},
	}
	for cmd, want := range cases {
		if got := bashPaths(cmd); !reflect.DeepEqual(got, want) {
			t.Errorf("bashPaths(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestTailReadsWholeLinesOnly(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.jsonl")
	os.WriteFile(p, []byte("one\ntw"), 0o644)
	tl := &tail{path: p}
	if got := tl.lines(); len(got) != 1 || string(got[0]) != "one" {
		t.Fatalf("first read = %q", got)
	}
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("o\nthree\n")
	f.Close()
	got := tl.lines()
	if len(got) != 2 || string(got[0]) != "two" || string(got[1]) != "three" {
		t.Fatalf("second read = %q", got)
	}
}

func TestReadGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	os.WriteFile(filepath.Join(dir, "src", "a.go"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("build/\n"), 0o644)
	git("add", ".")
	git("commit", "-qm", "init")
	os.WriteFile(filepath.Join(dir, "src", "a.go"), []byte("b"), 0o644)
	os.MkdirAll(filepath.Join(dir, "new"), 0o755)
	os.WriteFile(filepath.Join(dir, "new", "n.txt"), []byte("n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "build"), 0o755)
	os.WriteFile(filepath.Join(dir, "build", "out"), []byte("o"), 0o644)

	top := gitTop(dir)
	g := readGit(top)
	if !g.ok || g.changed != 2 {
		t.Fatalf("readGit: ok %v changed %d, want 2 changes", g.ok, g.changed)
	}
	if c := g.of(filepath.Join(top, "src", "a.go"), false); c != 'M' {
		t.Errorf("src/a.go = %q, want M", c)
	}
	if c := g.of(filepath.Join(top, "new", "n.txt"), false); c != '?' {
		t.Errorf("new/n.txt = %q, want ? from its untracked folder", c)
	}
	if !g.dirty[filepath.Join(top, "src")] {
		t.Error("src isn't marked as holding changes")
	}
	if !g.isIgnored(filepath.Join(top, "build"), true) || !g.isIgnored(filepath.Join(top, "build", "out"), false) {
		t.Error("build/ isn't ignored")
	}
}

func TestTreeFindOpensFolders(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755)
	os.WriteFile(filepath.Join(dir, "a", "b", "f.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "z.txt"), nil, 0o644)
	root := newRoot(dir)
	n := root.find(filepath.Join(dir, "a", "b", "f.txt"), true)
	if n == nil || n.name != "f.txt" {
		t.Fatalf("find = %v", n)
	}
	var names []string
	for _, r := range root.rows(true, nil) {
		names = append(names, r.name)
	}
	if want := []string{"a", "b", "f.txt", "z.txt"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("rows = %v, want %v", names, want)
	}
	if root.find("/elsewhere/x", true) != nil {
		t.Fatal("found a path outside the tree")
	}
}

func TestParseKeys(t *testing.T) {
	got := parseKeys([]byte("j\x1b[A\x1b[<0;5;7M\x1b[<64;1;1M\r\x1bé"))
	want := []key{{name: "j"}, {name: "up"}, {name: "click", x: 5, y: 7}, {name: "wheelup"}, {name: "enter"}, {name: "esc"}, {name: "é"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseKeys = %v, want %v", got, want)
	}
}

// With Claude in its place (or no Claude pane), q quits at once.
func TestQQuitsWhenNothingStandsIn(t *testing.T) {
	a := &app{}
	a.key(key{name: "q"})
	if !a.quit {
		t.Fatal("q didn't quit")
	}
}

// A second q soon after the first quits; another key in between cancels it.
func TestSecondQQuits(t *testing.T) {
	a := &app{quitAsk: time.Now()}
	a.key(key{name: "q"})
	if !a.quit {
		t.Fatal("second q didn't quit")
	}
	a = &app{quitAsk: time.Now()}
	a.key(key{name: "j"})
	if !a.quitAsk.IsZero() {
		t.Fatal("j didn't cancel the pending quit")
	}
}
