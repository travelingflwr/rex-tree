package main

// The menu: right-click a file or folder, or press x, for what the tree can
// do with it, along with every app that can open it. It shows in Rex's
// command palette through the rextree_pick action in rex/rextree.lua, which
// has room for long names and filters as you type. Without that action, or
// with REXTREE_MENU=tree, the tree draws it in its own pane.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"
)

const pickAction = "rextree_pick"

type menuItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Icon     string `json:"icon,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// menuState is a menu waiting for an answer, from the palette or in the tree.
type menuState struct {
	path  string
	title string
	items []menuItem
	cur   int
	shown bool // drawn in the tree, not the palette
}

// menuResult is the palette's answer. fallback asks the tree to draw the
// menu itself: the action isn't loaded, or no Rex app can show it.
type menuResult struct {
	id       string
	fallback bool
}

// --- What's on the menu ---

// menuItems lists what the tree can do with path, apps last but for paths.
func (a *app) menuItems(n *node, apps []appInfo) []menuItem {
	p := n.path
	rel := relTo(a.rootDir, p)
	mac := runtime.GOOS == "darwin"
	var items []menuItem
	add := func(id, title, sub, icon string) {
		items = append(items, menuItem{ID: id, Title: title, Subtitle: sub, Icon: icon})
	}
	host := a.hostName()
	if n.dir {
		if a.canMove() { // the first thing a folder offers, when Claude is beside it
			add("move", "Move "+host+" here", "/cd "+shortHome(p), "terminal")
		}
		if mac {
			add("finder", "Open in Finder", shortHome(p), "folder")
		} else {
			add("default", "Open in the file manager", shortHome(p), "folder")
		}
	} else {
		ext := strings.ToLower(filepath.Ext(p))
		where := host + "'s place"
		if a.swapPane() == "" {
			where = "a floating window"
		}
		switch {
		case binaryExt[ext]:
			add("open", "Open", "in the default app", "star")
		case markdownExt[ext]:
			add("open", "Read", "in rdxt, in "+where, "document")
			add("edit", "Edit", "in $EDITOR, in "+where, "code")
		default:
			add("open", "Open", "in $EDITOR, in "+where, "code")
		}
		if mac {
			if isText(p) {
				add("peek", "Preview", "space: in a floating window", "document")
			}
			add("ql", "Quick Look", "", "document")
			add("reveal", "Reveal in Finder", shortHome(filepath.Dir(p)), "folder")
		}
		if a.git.ok && a.git.of(p, false) != 0 {
			add("diff", "Diff against HEAD", "in nvim", "branch")
		}
	}
	for _, ap := range apps {
		it := menuItem{ID: "app:" + ap.path, Title: "Open with " + ap.name, Subtitle: shortHome(ap.path), Icon: ap.icon()}
		if ap.isDefault {
			it.Detail = "Default"
		}
		items = append(items, it)
	}
	if !mac && !n.dir {
		add("default", "Open with the default app", "o", "star")
	}
	if a.host != nil && a.claudeBlock != "" {
		add("mention", "Mention in "+host+"'s prompt", "@"+rel, "person")
	}

	if a.claudeBlock != "" {
		add("insert", "Type the path at the prompt beside", shellQuote(rel), "terminal")
	}
	add("copy-rel", "Copy the relative path", rel, "link")
	add("copy-abs", "Copy the full path", p, "link")
	return items
}

// run does what the menu's item id says.
func (a *app) runMenu(id, p string) {
	n := a.root.find(p, false)
	switch {
	case strings.HasPrefix(id, "app:"):
		app := strings.TrimPrefix(id, "app:")
		if err := exec.Command("open", "-a", app, p).Start(); err != nil {
			a.say("Couldn't open " + filepath.Base(p))
			return
		}
		a.say("Opened in " + strings.TrimSuffix(filepath.Base(app), ".app"))
	case id == "open" && n != nil:
		a.openFile(n, false)
	case id == "edit" && n != nil:
		a.openFile(n, true)
	case id == "ql":
		a.quickLook(p)
	case id == "peek":
		a.preview(p)
	case id == "reveal":
		exec.Command("open", "-R", p).Start()
	case id == "finder", id == "default":
		a.openDefault(p)
	case id == "diff":
		a.diff(n)
	case id == "mention":
		a.mention(p)
	case id == "move":
		a.moveHost(p)
	case id == "insert":
		a.insertPath(p)
	case id == "copy-rel":
		a.copy(relTo(a.rootDir, p))
	case id == "copy-abs":
		a.copy(p)
	}
}

// --- Showing it ---

// openMenu shows the menu for the selected row. Finding the apps and asking
// the palette both take a moment, so they run aside and the answer comes
// back to the main loop on a.menuCh.
func (a *app) openMenu() {
	if a.cur < 0 || a.cur >= len(a.rows) || a.menu != nil {
		return
	}
	n := a.rows[a.cur]
	m := &menuState{path: n.path, title: n.name}
	a.menu = m
	inTree := os.Getenv("REXTREE_MENU") == "tree"
	self := a.self()
	go func() {
		m.items = a.menuItems(n, findApps(n.path, n.dir))
		if inTree || self == "" {
			a.menuCh <- menuResult{fallback: true}
			return
		}
		a.menuCh <- pick(self, m.title, m.items)
	}()
}

// gotMenu takes the palette's answer.
func (a *app) gotMenu(r menuResult) {
	m := a.menu
	if m == nil {
		return
	}
	if r.fallback {
		m.shown = true
		return
	}
	a.menu = nil
	if r.id != "" {
		a.runMenu(r.id, m.path)
	}
}

// pick asks Rex's command palette, through the rextree_pick action.
func pick(block, title string, items []menuItem) menuResult {
	args, _ := json.Marshal(map[string]any{"title": title, "placeholder": "Filter actions and apps", "items": items})
	out, err := rex("do", "-s", block, "-b", block, pickAction, "--args", string(args), "--json")
	if err != nil {
		return menuResult{fallback: true} // most likely the action isn't loaded
	}
	return parsePick(out)
}

// parsePick reads the action's answer: {"id": ...} or {"why": ...}, maybe
// inside {"result": ...}. A why that means no palette asks for the tree's menu.
func parsePick(out []byte) menuResult {
	var v struct {
		ID     string          `json:"id"`
		Why    string          `json:"why"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(out, &v) != nil {
		return menuResult{fallback: true}
	}
	if len(v.Result) > 0 && v.Result[0] == '{' {
		return parsePick(v.Result)
	}
	switch {
	case v.ID != "":
		return menuResult{id: v.ID}
	case v.Why == "" || v.Why == "cancelled" || v.Why == "timeout" || v.Why == "busy":
		return menuResult{}
	}
	return menuResult{fallback: true} // no_client, unsupported, failed
}

// menuLines draws the menu in the tree.
func (a *app) menuLines(w, body int) []string {
	m := a.menu
	var out []string
	var t line
	t.add(cAccentB, " "+truncate(m.title, w-2))
	out = append(out, t.b.String())
	start := 0
	if m.cur >= body-1 {
		start = m.cur - body + 2
	}
	for i := start; i < len(m.items) && len(out) < body; i++ {
		it := m.items[i]
		l := line{sel: i == m.cur}
		l.add(cText, " "+truncate(it.Title, w-2))
		if it.Detail != "" && l.w+runewidth.StringWidth(it.Detail)+3 < w {
			l.right(cMuted, it.Detail, w-1)
		}
		l.pad(w)
		out = append(out, l.b.String())
	}
	for len(out) < body {
		out = append(out, "")
	}
	return out
}

func (a *app) menuKey(k key) {
	m := a.menu
	if !m.shown {
		if k.name == "esc" {
			a.menu = nil // stop waiting; the palette's answer is dropped
		}
		return
	}
	switch k.name {
	case "esc", "q", "x", "left", "h":
		a.menu = nil
	case "up", "k":
		m.cur = max(0, m.cur-1)
	case "down", "j", "tab":
		m.cur = min(len(m.items)-1, m.cur+1)
	case "enter", "right", "l":
		a.menu = nil
		if m.cur < len(m.items) {
			a.runMenu(m.items[m.cur].ID, m.path)
		}
	case "click", "rclick":
		i := k.y - headLines - 2 // under the title
		a.menu = nil
		if i >= 0 && i < len(m.items) && k.name == "click" {
			a.runMenu(m.items[i].ID, m.path)
		}
	}
}

// --- Apps that open a file ---

type appInfo struct {
	name, path string
	isDefault  bool
}

func (ap appInfo) icon() string {
	switch {
	case ap.isDefault:
		return "star"
	case editorApps[ap.name]:
		return "code"
	case browserApps[ap.name]:
		return "globe"
	case terminalApps[ap.name]:
		return "terminal"
	}
	return "document"
}

var (
	editorApps   = map[string]bool{"Zed": true, "Cursor": true, "Visual Studio Code": true, "Sublime Text": true, "Xcode": true, "Nova": true, "BBEdit": true, "TextEdit": true}
	browserApps  = map[string]bool{"Safari": true, "Google Chrome": true, "Brave Browser": true, "Firefox": true, "Arc": true, "Ladybird": true}
	terminalApps = map[string]bool{"Rex": true, "Ghostty": true, "iTerm": true, "Terminal": true, "Warp": true}
	// Finder has its own entry; the rest only add Quick Look support.
	skipApps = map[string]bool{"Finder": true, "QLMarkdown": true, "Syntax Highlight": true}
	// Editors that can open any text file or a folder, though macOS may not
	// say so for a .gitignore or a folder.
	extraApps = []string{"Zed", "Cursor", "Visual Studio Code", "Sublime Text", "Nova", "BBEdit"}
)

// appsJXA asks macOS which apps can open a file, and which is its default.
const appsJXA = `ObjC.import("AppKit");
function run(argv) {
  var url = $.NSURL.fileURLWithPath(argv[0]);
  var ws = $.NSWorkspace.sharedWorkspace;
  var def = ws.URLForApplicationToOpenURL(url);
  var urls = ws.URLsForApplicationsToOpenURL(url);
  var apps = [];
  if (urls && !urls.isNil()) for (var i = 0; i < urls.count; i++) apps.push(ObjC.unwrap(urls.objectAtIndex(i).path));
  return JSON.stringify({ default: def && !def.isNil() ? ObjC.unwrap(def.path) : null, apps: apps });
}`

// findApps lists the apps that can open p, the default first. Only on a Mac.
func findApps(p string, dir bool) []appInfo {
	if runtime.GOOS != "darwin" {
		return nil
	}
	var res struct {
		Default string   `json:"default"`
		Apps    []string `json:"apps"`
	}
	cmd := exec.Command("osascript", "-l", "JavaScript", "-e", appsJXA, p)
	done := make(chan []byte, 1)
	go func() { out, _ := cmd.Output(); done <- out }()
	select {
	case out := <-done:
		json.Unmarshal(out, &res)
	case <-time.After(3 * time.Second):
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
	}
	home, _ := os.UserHomeDir()
	var extra []string
	if dir || !binaryExt[strings.ToLower(filepath.Ext(p))] {
		for _, name := range extraApps {
			for _, d := range appDirs(home) {
				if q := filepath.Join(d, name+".app"); exists(q) {
					extra = append(extra, q)
					break
				}
			}
		}
	}
	return rankApps(res.Apps, res.Default, extra, home, dir)
}

func appDirs(home string) []string {
	return []string{"/Applications", filepath.Join(home, "Applications"), "/System/Applications", "/System/Applications/Utilities"}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// rankApps drops duplicates, helpers inside other apps and apps outside the
// Applications folders, then puts the default first, editors next.
func rankApps(found []string, def string, extra []string, home string, dir bool) []appInfo {
	byName := map[string]appInfo{}
	addApp := func(p string, isDef, force bool) {
		base := filepath.Base(p)
		if p == "" || !strings.HasSuffix(base, ".app") || strings.HasPrefix(base, ".") || (!force && !cleanApp(p, home)) {
			return // a hidden or renamed bundle, like .Tern.app.old-1, or a helper
		}
		name := strings.TrimSuffix(filepath.Base(p), ".app")
		if skipApps[name] {
			return
		}
		if old, ok := byName[name]; !ok || (isDef && !old.isDefault) {
			byName[name] = appInfo{name: name, path: p, isDefault: isDef}
		}
	}
	// A folder's default is Finder, which has its own entry.
	addApp(def, !dir, true)
	for _, p := range found {
		addApp(p, p == def && !dir, false)
	}
	for _, p := range extra {
		addApp(p, false, false)
	}
	var apps []appInfo
	for _, ap := range byName {
		apps = append(apps, ap)
	}
	rank := func(ap appInfo) int {
		switch {
		case ap.isDefault:
			return 0
		case editorApps[ap.name]:
			return 1
		}
		return 2
	}
	sort.Slice(apps, func(i, j int) bool {
		if ri, rj := rank(apps[i]), rank(apps[j]); ri != rj {
			return ri < rj
		}
		return strings.ToLower(apps[i].name) < strings.ToLower(apps[j].name)
	})
	if len(apps) > 15 {
		apps = apps[:15]
	}
	return apps
}

// cleanApp is true for an app right in an Applications folder, not a helper
// inside another app (Xcode.app/Contents/Applications/Instruments.app).
func cleanApp(p, home string) bool {
	for _, d := range appDirs(home) {
		if filepath.Dir(p) == d {
			return true
		}
	}
	return false
}

// --- Quick Look, and the path at a prompt ---

// preview is space on a file. Text and code show in a floating Rex window,
// in bat (or less), where q closes them. Images, PDFs and other files that
// aren't text show in Quick Look on a Mac, the default app elsewhere.
func (a *app) preview(p string) {
	if isText(p) {
		a.closeQuickLook()
		if err := float(a.self(), pagerCmd(p), filepath.Dir(p), filepath.Base(p)); err != nil {
			a.say(err.Error())
		}
		return
	}
	a.quickLook(p)
}

// isText is true for a file that has no NUL in its first 8 KB.
func isText(p string) bool {
	if binaryExt[strings.ToLower(filepath.Ext(p))] {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8192)
	n, _ := f.Read(buf)
	return !strings.ContainsRune(string(buf[:n]), 0)
}

// pagerCmd shows a text file: bat with line numbers, paged even when it
// fits (so the window stays until q), or less.
func pagerCmd(p string) []string {
	if bat, err := exec.LookPath("bat"); err == nil {
		return []string{"env", "BAT_PAGER=less -R", bat, "--paging=always", "--style=numbers,header,grid", p}
	}
	return []string{"less", "-R", p}
}

// quickLook shows a file in Quick Look, the way space does in Finder. Space
// on the same file again closes it. Elsewhere than a Mac, the default app.
func (a *app) quickLook(p string) {
	if runtime.GOOS != "darwin" {
		a.openDefault(p)
		return
	}
	same := a.qlPath == p
	a.closeQuickLook()
	if same {
		return
	}
	cmd := exec.Command("qlmanage", "-p", p)
	if cmd.Start() != nil {
		a.say("Couldn't Quick Look " + filepath.Base(p))
		return
	}
	a.ql, a.qlPath = cmd, p
	go func() {
		cmd.Wait()
		a.qlDone <- cmd
	}()
}

func (a *app) closeQuickLook() {
	if a.ql != nil && a.ql.Process != nil {
		a.ql.Process.Kill()
	}
	a.ql, a.qlPath = nil, ""
}

// insertPath types a path at the prompt in the pane beside the tree: a
// shell's, or the agent's. It's relative to that pane's folder, and quoted
// for a shell.
func (a *app) insertPath(p string) {
	if a.claudeBlock == "" {
		a.copy(p)
		return
	}
	dir := a.shellCwd
	if a.host != nil {
		dir = a.host.cwd()
	}
	if dir == "" {
		dir = a.rootDir
	}
	q := shellQuote(relTo(dir, p))
	if _, err := rex("send", "-b", a.claudeBlock, q+" "); err != nil {
		a.say(err.Error())
		return
	}
	rex("focus", a.claudeBlock)
	a.say("Typed " + q)
}

// shellQuote quotes s for a shell when it needs it.
func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-/+@%:,=", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
