package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type node struct {
	name, path string
	dir, link  bool
	parent     *node
	kids       []*node
	loaded     bool
	open       bool
	mod        time.Time // the folder's time when it was read
	size       int64     // a file's size; -1 when unknown
	depth      int
}

// skipNames are never shown.
var skipNames = map[string]bool{".git": true, ".DS_Store": true}

func newRoot(dir string) *node {
	return &node{name: filepath.Base(dir), path: dir, dir: true, open: true, depth: -1}
}

func (n *node) hidden() bool { return strings.HasPrefix(n.name, ".") }

// load reads a folder, keeping what it already knew about the entries that
// are still there (which folders are open, and what's in them).
func (n *node) load() {
	entries, err := os.ReadDir(n.path)
	if st, err := os.Stat(n.path); err == nil {
		n.mod = st.ModTime()
	}
	n.loaded = true
	if err != nil {
		n.kids = nil
		return
	}
	old := map[string]*node{}
	for _, k := range n.kids {
		old[k.name] = k
	}
	kids := make([]*node, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if skipNames[name] {
			continue
		}
		p := filepath.Join(n.path, name)
		dir := e.IsDir()
		link := e.Type()&os.ModeSymlink != 0
		if link {
			if st, err := os.Stat(p); err == nil {
				dir = st.IsDir()
			}
		}
		size := int64(-1)
		if !dir {
			if st, err := os.Stat(p); err == nil {
				size = st.Size()
			}
		}
		if k, ok := old[name]; ok && k.dir == dir {
			k.link, k.size = link, size
			kids = append(kids, k)
			continue
		}
		kids = append(kids, &node{name: name, path: p, dir: dir, link: link, size: size, parent: n, depth: n.depth + 1})
	}
	sort.Slice(kids, func(i, j int) bool {
		if kids[i].dir != kids[j].dir {
			return kids[i].dir
		}
		a, b := strings.ToLower(kids[i].name), strings.ToLower(kids[j].name)
		if a != b {
			return a < b
		}
		return kids[i].name < kids[j].name
	})
	n.kids = kids
}

// refresh re-reads open folders whose time changed: something was added,
// removed or renamed in them.
func (n *node) refresh() bool {
	changed := false
	if n.loaded {
		if st, err := os.Stat(n.path); err == nil && !st.ModTime().Equal(n.mod) {
			n.load()
			changed = true
		}
	}
	if n.open {
		for _, k := range n.kids {
			if k.dir && k.loaded && k.refresh() {
				changed = true
			}
		}
	}
	return changed
}

// rows lists what shows: the open folders' entries, depth first.
func (n *node) rows(showHidden bool, out []*node) []*node {
	if !n.loaded {
		n.load()
	}
	for _, k := range n.kids {
		if !showHidden && k.hidden() {
			continue
		}
		out = append(out, k)
		if k.dir && k.open {
			out = k.rows(showHidden, out)
		}
	}
	return out
}

// find returns the node for path under n, opening folders on the way when
// open is set. It returns nil for a path outside n or one that isn't there.
func (n *node) find(path string, open bool) *node {
	rel, err := filepath.Rel(n.path, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		if rel == "." {
			return n
		}
		return nil
	}
	cur := n
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if !cur.loaded {
			cur.load()
		}
		var next *node
		for _, k := range cur.kids {
			if k.name == part {
				next = k
				break
			}
		}
		if next == nil {
			return nil
		}
		if next != nil && next.dir && next.path != path && open {
			next.open = true
		}
		cur = next
	}
	return cur
}

// collapseAll closes every folder under n.
func (n *node) collapseAll() {
	for _, k := range n.kids {
		if k.dir {
			k.open = false
			k.collapseAll()
		}
	}
}

// relTo returns p relative to dir, or p when it isn't under dir.
func relTo(dir, p string) string {
	if r, err := filepath.Rel(dir, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return p
}
