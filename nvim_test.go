package main

import "testing"

func TestVimEscape(t *testing.T) {
	for in, want := range map[string]string{
		"/a/b.go":         "/a/b.go",
		"/a/my file.go":   `/a/my\ file.go`,
		"/a/100%#|x.md":   `/a/100\%\#\|x.md`,
		"/a/it's [1].txt": `/a/it's\ \[1].txt`,
	} {
		if got := vimEscape(in); got != want {
			t.Errorf("vimEscape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVimString(t *testing.T) {
	if got, want := vimString("drop it's"), "'drop it''s'"; got != want {
		t.Errorf("vimString = %q, want %q", got, want)
	}
}

func TestSideOr(t *testing.T) {
	for in, want := range map[string]string{"": "right", "right": "right", "left": "left", "up": "right"} {
		if got := sideOr(in); got != want {
			t.Errorf("sideOr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsNvim(t *testing.T) {
	if !isNvim([]string{"/opt/homebrew/bin/nvim", "-u", "x"}) || isNvim([]string{"vim"}) || isNvim(nil) {
		t.Error("isNvim")
	}
}
