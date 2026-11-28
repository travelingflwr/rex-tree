package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Colors, as SGR parameters. Truecolor, in the One Dark family that
// claude-code-filetree uses: blue folders, purple reads, orange writes.
const (
	cAccent   = "38;2;97;175;239"   // folders, the repo name
	cAccentB  = "1;38;2;97;175;239" // folder names
	cBranch   = "1;38;2;229;192;123"
	cMuted    = "38;2;127;132;142" // sizes, labels, hidden files
	cFaint    = "38;2;92;99;112"   // ignored files, placeholders
	cText     = ""                 // the terminal's own color
	cRead     = "38;2;198;120;221"
	cReadHi   = "1;38;2;235;180;255"
	cWrite    = "38;2;209;154;102"
	cWriteHi  = "1;38;2;255;196;120"
	cSelectBg = "48;2;44;49;60"
	cHeadLine = "38;2;62;68;81"
)

var statusColor = map[byte]string{
	'M': "38;2;229;192;123", 'A': "38;2;152;195;121", '?': "38;2;152;195;121",
	'D': "38;2;224;108;117", 'R': "38;2;86;182;194", 'U': "38;2;224;108;117",
}

// glyphs is the icon set: Nerd Font icons, or plain Unicode for fonts
// without them (REXTREE_ICONS=plain).
type glyphs struct {
	nerd                         bool
	repo, branch, search, closed string
	open, dirClosed, dirOpen     string
	hidden, collapse, reload     string
	clean, dirty                 string
}

func pickGlyphs() glyphs {
	if os.Getenv("REXTREE_ICONS") == "plain" {
		return glyphs{repo: "◆", branch: "⎇", search: "⌕", closed: "▸", open: "▾",
			hidden: "◌", collapse: "⊟", reload: "↻", clean: "◆", dirty: "●"}
	}
	return glyphs{nerd: true,
		repo: "", branch: "", search: "", closed: "▸", open: "▾",
		dirClosed: "", dirOpen: "",
		hidden: "", collapse: "", reload: "", clean: "◆", dirty: "●"}
}

// fileIcons are Nerd Font icons by extension, or by whole name.
var fileIcons = map[string]string{
	".go": "", ".mod": "", ".sum": "",
	".md": "", ".markdown": "", ".dok": "",
	".json": "", ".yml": "", ".yaml": "", ".toml": "",
	".sh": "", ".bash": "", ".zsh": "", ".fish": "",
	".py": "", ".js": "", ".mjs": "", ".ts": "", ".tsx": "", ".jsx": "",
	".html": "", ".css": "", ".swift": "", ".lua": "", ".rs": "",
	".rb": "", ".c": "", ".h": "", ".cpp": "",
	".png": "", ".jpg": "", ".jpeg": "", ".gif": "", ".svg": "", ".webp": "",
	".pdf": "", ".zip": "", ".gz": "", ".tar": "",
	".txt": "", ".log": "", ".lock": "", ".plist": "",
	"LICENSE": "", "LICENSE.md": "", "Makefile": "", "Dockerfile": "",
	".gitignore": "", ".gitattributes": "", ".gitmodules": "",
}

func (g glyphs) icon(n *node) string {
	if !g.nerd {
		return ""
	}
	if n.dir {
		if n.open {
			return g.dirOpen
		}
		return g.dirClosed
	}
	if ic, ok := fileIcons[n.name]; ok {
		return ic
	}
	if ic, ok := fileIcons[strings.ToLower(filepath.Ext(n.name))]; ok {
		return ic
	}
	return ""
}

// humanSize writes a size the way Finder does: 207 B, 6.3 KB, 22 KB.
func humanSize(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10) + " B"
	}
	units := []string{"KB", "MB", "GB", "TB"}
	f := float64(n)
	for _, u := range units {
		f /= 1000
		if f < 1000 || u == "TB" {
			if f < 10 {
				return strconv.FormatFloat(f, 'f', 1, 64) + " " + u
			}
			return strconv.FormatFloat(f, 'f', 0, 64) + " " + u
		}
	}
	return ""
}
