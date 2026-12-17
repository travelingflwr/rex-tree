package main

import (
	"reflect"
	"testing"
	"time"
)

func TestCodexEditsFindsPatchesAndRedirections(t *testing.T) {
	l := &agentLog{app: "codex", cwd: "/repo"}
	cases := []struct {
		line string
		want []string
	}{
		// apply_patch as its own tool call.
		{`{"timestamp":"2026-12-17T10:00:00Z","type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","input":"*** Begin Patch\n*** Update File: src/a.go\n@@\n*** Add File: /repo/b.md\n+x\n*** End Patch"}}`,
			[]string{"/repo/src/a.go", "/repo/b.md"}},
		// A patch that code mode builds as a JavaScript string.
		{`{"timestamp":"2026-12-17T10:00:00Z","type":"response_item","payload":{"type":"custom_tool_call","name":"exec","input":"const patch = \"*** Begin Patch\\n*** Delete File: /repo/old.txt\\n*** End Patch\""}}`,
			[]string{"/repo/old.txt"}},
		// A shell command that writes with a redirection, in its workdir.
		{`{"timestamp":"2026-12-17T10:00:00Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"echo hi > notes/out.txt\",\"workdir\":\"/repo/sub\"}"}}`,
			[]string{"/repo/sub/notes/out.txt"}},
		// Reads aren't edits.
		{`{"timestamp":"2026-12-17T10:00:00Z","type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"cat src/a.go\"}"}}`,
			nil},
	}
	for _, c := range cases {
		got, _ := codexEdits([]byte(c.line), l)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("codexEdits(%s)\n got %v\nwant %v", c.line[:60], got, c.want)
		}
	}
}

func TestCodexEditsFollowsTheTurnFolder(t *testing.T) {
	l := &agentLog{app: "codex", cwd: "/a"}
	codexEdits([]byte(`{"type":"turn_context","payload":{"cwd":"/b"}}`), l)
	got, _ := codexEdits([]byte(`{"type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","input":"*** Update File: x.go\n"}}`), l)
	if !reflect.DeepEqual(got, []string{"/b/x.go"}) {
		t.Errorf("got %v, want /b/x.go", got)
	}
}

func TestDoneTurnsIdleAfterADay(t *testing.T) {
	g := &agent{State: "done", Updated: time.Now().Add(-2 * time.Hour)}
	if s := g.shownState(); s != "done" {
		t.Errorf("a recent done shows %q", s)
	}
	g.Updated = time.Now().Add(-25 * time.Hour)
	if s := g.shownState(); s != "idle" {
		t.Errorf("a day-old done shows %q", s)
	}
	g.State = "blocked"
	if s := g.shownState(); s != "blocked" {
		t.Errorf("an old blocked shows %q", s)
	}
}

func TestAgentNamePrefersTheTitle(t *testing.T) {
	g := &agent{App: "claude-code", Title: "✳ Fix the login page", Msg: "Running tests", Session: "work"}
	if n := g.name(); n != "Fix the login page" {
		t.Errorf("name %q", n)
	}
	g.Title = "claude"
	if n := g.name(); n != "Running tests" {
		t.Errorf("name %q", n)
	}
	g.Msg = ""
	if n := g.name(); n != "work" {
		t.Errorf("name %q", n)
	}
}

func TestCodexEventsReadsAndWrites(t *testing.T) {
	cwd := "/r"
	got := map[string]kind{}
	for _, line := range []string{
		`{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{\"cmd\":\"cat src/a.go > out.txt\",\"workdir\":\"/w\"}"}}`,
		`{"type":"response_item","payload":{"type":"function_call","name":"shell","arguments":"{\"command\":[\"bash\",\"-lc\",\"sed -n 1,5p b.rs\"]}"}}`,
		"{\"type\":\"response_item\",\"payload\":{\"type\":\"custom_tool_call\",\"name\":\"exec\",\"input\":\"text((await tools.exec_command({cmd:`head docs/x.md`})).output)\"}}",
	} {
		for _, ev := range codexEvents([]byte(line), &cwd) {
			got[ev.path] = ev.kind
		}
	}
	want := map[string]kind{"/w/src/a.go": kRead, "/w/out.txt": kWrite, "/r/b.rs": kRead, "/r/docs/x.md": kRead}
	for p, k := range want {
		if got[p] != k {
			t.Errorf("%s: got %v want %v (all: %v)", p, got[p], k, got)
		}
	}
}
