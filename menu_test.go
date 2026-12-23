package main

import (
	"reflect"
	"testing"
)

func TestParsePick(t *testing.T) {
	for in, want := range map[string]menuResult{
		`{"id":"ql"}`:                        {id: "ql"},
		`{"result":{"id":"app:/A/Zed.app"}}`: {id: "app:/A/Zed.app"},
		`{"why":"cancelled"}`:                {},
		`{"result":{"why":"timeout"}}`:       {},
		`{}`:                                 {},
		`{"why":"no_client"}`:                {fallback: true},
		`{"result":{"why":"unsupported"}}`:   {fallback: true},
		`not json`:                           {fallback: true},
	} {
		if got := parsePick([]byte(in)); got != want {
			t.Errorf("parsePick(%s) = %+v, want %+v", in, got, want)
		}
	}
}

func TestParseEvent(t *testing.T) {
	const b = "block:1"
	wrap := func(ev string) []byte {
		return []byte(`{"type":"session_event","payload":{"session_id":"s","event":` + ev + `}}`)
	}
	cases := []struct {
		line string
		want rexEvent
		ok   bool
	}{
		{`{"type":"block_event","payload":{"block_id":"block:1","name":"pwd_changed","payload":{"pwd":"file://Nova.local/tmp/a%20b"}}}`, rexEvent{kind: "pwd", pwd: "/tmp/a b"}, true},
		{`{"type":"block_event","payload":{"block_id":"block:1","name":"child_exited","payload":{"exit_code":3}}}`, rexEvent{kind: "exited"}, true},
		{`{"type":"block_event","payload":{"block_id":"block:1","name":"process_changed","payload":{}}}`, rexEvent{kind: "process"}, true},
		{`{"type":"block_event","payload":{"block_id":"block:1","name":"size_changed","payload":{"columns":141}}}`, rexEvent{kind: "size", cols: 141}, true},
		{`{"type":"block_closed","payload":{"block_id":"block:1","reason":"exit"}}`, rexEvent{kind: "closed"}, true},
		{`{"type":"block_closed","payload":{"block_id":"block:2"}}`, rexEvent{}, false},
		{`{"type":"block_event","payload":{"block_id":"block:1","name":"bell","payload":{}}}`, rexEvent{}, false},
		{`{"type":"client_connected","payload":{"client_id":"c"}}`, rexEvent{}, false},
	}
	for _, c := range cases {
		got, ok := parseEvent(wrap(c.line), b)
		if got != c.want || ok != c.ok {
			t.Errorf("parseEvent(%s) = %+v %v, want %+v %v", c.line, got, ok, c.want, c.ok)
		}
	}
}

func TestRankApps(t *testing.T) {
	found := []string{
		"/Applications/Safari.app",
		"/Applications/Xcode.app/Contents/Applications/Instruments.app", // a helper: dropped
		"/Applications/Zed.app",
		"/System/Library/CoreServices/Finder.app", // not in an Applications folder
		"/Applications/Typora.app",
	}
	got := rankApps(found, "/Applications/Typora.app", []string{"/Applications/Zed.app", "/Applications/Cursor.app"}, "/Users/x", false)
	var names []string
	for _, ap := range got {
		names = append(names, ap.name)
	}
	if want := []string{"Typora", "Cursor", "Zed", "Safari"}; !reflect.DeepEqual(names, want) {
		t.Errorf("rankApps = %v, want %v", names, want)
	}
	if !got[0].isDefault || got[0].icon() != "star" || got[1].icon() != "code" || got[3].icon() != "globe" {
		t.Errorf("default and icons wrong: %+v", got)
	}
	// A stale bundle macOS still names as the default isn't offered.
	if got := rankApps([]string{"/Applications/Zed.app"}, "/Applications/.Tern.app.old-1796", nil, "/Users/x", false); len(got) != 1 || got[0].name != "Zed" {
		t.Errorf("stale default = %+v", got)
	}
	// A folder's default (Finder) has its own entry, and nothing is marked default.
	dir := rankApps([]string{"/Applications/Zed.app"}, "/System/Library/CoreServices/Finder.app", nil, "/Users/x", true)
	if len(dir) != 1 || dir[0].isDefault {
		t.Errorf("folder apps = %+v", dir)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"src/main.go": "src/main.go",
		"a b.txt":     "'a b.txt'",
		"it's":        `'it'\''s'`,
		"$HOME":       "'$HOME'",
		"":            "''",
		"x@2x.png":    "x@2x.png",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestVersionLess(t *testing.T) {
	if !versionLess("0.4.9", "0.5.0") || versionLess("0.5.0", "0.5.0") || versionLess("0.10.0", "0.5.0") {
		t.Error("versionLess compares numbers, not strings")
	}
}

func TestFirstLeaf(t *testing.T) {
	n := map[string]any{"split": map[string]any{
		"before": map[string]any{"split": map[string]any{
			"before": map[string]any{"block_id": "block:a"},
			"after":  map[string]any{"block_id": "block:b"},
		}},
		"after": map[string]any{"block_id": "block:c"},
	}}
	if got := firstLeaf(n); got != "block:a" {
		t.Errorf("firstLeaf = %s", got)
	}
}

func TestLineCwd(t *testing.T) {
	for in, want := range map[string]struct {
		dir   string
		moved bool
	}{
		`{"type":"user","cwd":"/Users/x/gadwall","message":{}}`:                        {"/Users/x/gadwall", false},
		`{"type":"relocated","relocatedCwd":"/Users/x/gadwall","sessionId":"s"}`:       {"/Users/x/gadwall", true},
		`{"type":"system","subtype":"local_command","cwd":"/Users/x","content":"/cd"}`: {"/Users/x", false},
		`{"type":"summary"}`: {"", false},
	} {
		dir, moved := lineCwd([]byte(in))
		if dir != want.dir || moved != want.moved {
			t.Errorf("lineCwd(%s) = %q %v, want %q %v", in, dir, moved, want.dir, want.moved)
		}
	}
}

func TestThemeColors(t *testing.T) {
	for hex, want := range map[string]string{
		"00add8": "36", // Go's cyan
		"e44d26": "31", // HTML's red-orange
		"cbcb41": "33", // JSON's yellow
		"89e051": "32", // shell's green
		"519aba": "34", // Markdown's blue
		"a074c4": "35", // YAML's purple
		"6d8086": "2",  // grey
		"":       "",
	} {
		if got := sgr(hex); got != want {
			t.Errorf("sgr(%s) = %s, want %s", hex, got, want)
		}
	}
}
