package main

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// gitState is what git says about the tree: the branch, and each changed
// file's status by absolute path.
type gitState struct {
	ok            bool
	top           string
	branch        string
	ahead, behind int
	status        map[string]byte // M A D R ? U
	dirty         map[string]bool // folders holding changes
	ignored       []string        // ignored paths; folders end with /
	changed       int
}

func gitTop(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return ""
	}
	return filepath.Clean(strings.TrimSpace(string(out)))
}

func readGit(top string) gitState {
	g := gitState{top: top, status: map[string]byte{}, dirty: map[string]bool{}}
	if top == "" {
		return g
	}
	out, err := exec.Command("git", "-C", top, "--no-optional-locks", "status",
		"--porcelain=v2", "-z", "--branch", "--ignored").Output()
	if err != nil {
		return g
	}
	g.ok = true
	recs := bytes.Split(out, []byte{0})
	for i := 0; i < len(recs); i++ {
		r := string(recs[i])
		if r == "" {
			continue
		}
		switch {
		case strings.HasPrefix(r, "# branch.head "):
			g.branch = strings.TrimPrefix(r, "# branch.head ")
		case strings.HasPrefix(r, "# branch.ab "):
			f := strings.Fields(strings.TrimPrefix(r, "# branch.ab "))
			if len(f) == 2 {
				g.ahead, _ = strconv.Atoi(strings.TrimPrefix(f[0], "+"))
				g.behind, _ = strconv.Atoi(strings.TrimPrefix(f[1], "-"))
			}
		case strings.HasPrefix(r, "1 "), strings.HasPrefix(r, "2 "):
			f := strings.SplitN(r, " ", 9)
			n := 9
			if r[0] == '2' {
				f = strings.SplitN(r, " ", 10)
				n = 10
				i++ // the original path follows
			}
			if len(f) < n {
				continue
			}
			xy := f[1]
			c := xy[1]
			if c == '.' {
				c = xy[0]
			}
			if c == 'T' {
				c = 'M'
			}
			if r[0] == '2' {
				c = 'R'
			}
			g.set(f[n-1], c)
		case strings.HasPrefix(r, "u "):
			f := strings.SplitN(r, " ", 11)
			if len(f) == 11 {
				g.set(f[10], 'U')
			}
		case strings.HasPrefix(r, "? "):
			g.set(r[2:], '?')
		case strings.HasPrefix(r, "! "):
			p := filepath.Join(top, r[2:])
			if strings.HasSuffix(r, "/") {
				p += "/"
			}
			g.ignored = append(g.ignored, p)
		}
	}
	return g
}

func (g *gitState) set(rel string, c byte) {
	dir := strings.HasSuffix(rel, "/")
	p := filepath.Join(g.top, rel)
	if dir {
		p += "/"
	}
	g.status[p] = c
	g.changed++
	for d := filepath.Dir(filepath.Clean(p)); len(d) >= len(g.top) && d != "."; d = filepath.Dir(d) {
		g.dirty[d] = true
		if d == g.top {
			break
		}
	}
}

// of returns a path's status: its own, or that of an untracked folder
// holding it.
func (g *gitState) of(p string, dir bool) byte {
	if !g.ok {
		return 0
	}
	if dir {
		if c, ok := g.status[p+"/"]; ok {
			return c
		}
	} else if c, ok := g.status[p]; ok {
		return c
	}
	for d := filepath.Dir(p); len(d) > len(g.top); d = filepath.Dir(d) {
		if c, ok := g.status[d+"/"]; ok && c == '?' {
			return c
		}
	}
	return 0
}

func (g *gitState) isIgnored(p string, dir bool) bool {
	for _, ig := range g.ignored {
		if strings.HasSuffix(ig, "/") {
			if p+"/" == ig || strings.HasPrefix(p, ig) {
				return true
			}
		} else if p == ig {
			return true
		}
	}
	return false
}
