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
// without them (REXTREE_ICONS=plain). REXTREE_ICONS=mono keeps the Nerd
// Font icons but draws them all in one color.
type glyphs struct {
	nerd, mono                   bool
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
	return glyphs{nerd: true, mono: os.Getenv("REXTREE_ICONS") == "mono",
		repo: "", branch: "", search: "", closed: "▸", open: "▾",
		dirClosed: "", dirOpen: "",
		hidden: "", collapse: "", reload: "", clean: "◆", dirty: "●"}
}

// fileIcon is a Nerd Font icon and its color, an RGB hex like the ones
// editors use for the language.
type fileIcon struct{ glyph, color string }

// fileIcons are by extension, or by whole name.
var fileIcons = map[string]fileIcon{
	".go": {"\ue627", "00add8"}, ".mod": {"\ue627", "00add8"}, ".sum": {"\ue627", "6d8086"},
	".md": {"\uf48a", "519aba"}, ".markdown": {"\uf48a", "519aba"}, ".dok": {"\uf48a", "519aba"},
	".json": {"\ue60b", "cbcb41"}, ".jsonc": {"\ue60b", "cbcb41"},
	".yml": {"\uf481", "a074c4"}, ".yaml": {"\uf481", "a074c4"}, ".toml": {"\uf481", "9c4221"},
	".ini": {"\ue615", "6d8086"}, ".conf": {"\ue615", "6d8086"}, ".env": {"\ue615", "faf743"},
	".sh": {"\uf489", "89e051"}, ".bash": {"\uf489", "89e051"}, ".zsh": {"\uf489", "89e051"}, ".fish": {"\uf489", "89e051"},
	".ps1": {"\ue795", "4273ca"}, ".bat": {"\ue795", "4273ca"},
	".py": {"\ue606", "ffbc03"}, ".js": {"\ue60c", "cbcb41"}, ".mjs": {"\ue60c", "cbcb41"},
	".ts": {"\ue628", "519aba"}, ".tsx": {"\ue7ba", "20c2e3"}, ".jsx": {"\ue7ba", "20c2e3"},
	".html": {"\ue60e", "e44d26"}, ".css": {"\ue614", "42a5f5"}, ".scss": {"\ue603", "f55385"},
	".xml": {"\ue619", "e37933"}, ".swift": {"\ue755", "e37933"}, ".lua": {"\ue620", "51a0cf"},
	".rs": {"\ue7a8", "dea584"}, ".rb": {"\ue791", "e0605a"}, ".java": {"\ue738", "cc3e44"},
	".kt": {"\ue634", "7f52ff"}, ".php": {"\ue608", "a074c4"}, ".sql": {"\ue706", "dad8d8"},
	".c": {"\ue61e", "599eff"}, ".h": {"\ue61e", "a074c4"}, ".cpp": {"\ue61d", "f34b7d"},
	".png": {"\uf1c5", "a074c4"}, ".jpg": {"\uf1c5", "a074c4"}, ".jpeg": {"\uf1c5", "a074c4"},
	".gif": {"\uf1c5", "a074c4"}, ".svg": {"\uf1c5", "ffb13b"}, ".webp": {"\uf1c5", "a074c4"},
	".pdf": {"\uf1c1", "e0605a"}, ".csv": {"\uf1c3", "89e051"},
	".zip": {"\uf1c6", "eca517"}, ".gz": {"\uf1c6", "eca517"}, ".tar": {"\uf1c6", "eca517"},
	".txt": {"\uf15c", "89a0a8"}, ".log": {"\uf15c", "6d8086"}, ".lock": {"\uf023", "6d8086"},
	".plist":  {"\uf15c", "6d8086"},
	"LICENSE": {"\uf24e", "d0bf41"}, "LICENSE.md": {"\uf24e", "d0bf41"},
	"Makefile": {"\uf489", "6d8086"}, "Dockerfile": {"\uf308", "458ee6"},
	".gitignore": {"\ue702", "f14c28"}, ".gitattributes": {"\ue702", "f14c28"}, ".gitmodules": {"\ue702", "f14c28"},
}

// defaultIcon is for files with no icon of their own.
var defaultIcon = fileIcon{"\uf15b", ""}

// sgr turns a hex color into an SGR parameter; "" stays "" (no color).
func sgr(hex string) string {
	if len(hex) != 6 {
		return ""
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return ""
	}
	return "38;2;" + strconv.Itoa(int(v>>16)) + ";" + strconv.Itoa(int(v>>8&0xff)) + ";" + strconv.Itoa(int(v&0xff))
}

// icon returns a node's icon and its color as an SGR parameter. The color
// is "" for folders, files without a color of their own, and in mono mode
// (REXTREE_ICONS=mono); the row then picks one.
func (g glyphs) icon(n *node) (string, string) {
	if !g.nerd {
		return "", ""
	}
	if n.dir {
		if n.open {
			return g.dirOpen, ""
		}
		return g.dirClosed, ""
	}
	ic, ok := fileIcons[n.name]
	if !ok {
		ic, ok = fileIcons[strings.ToLower(filepath.Ext(n.name))]
	}
	if !ok {
		ic = defaultIcon
	}
	if g.mono {
		return ic.glyph, ""
	}
	return ic.glyph, sgr(ic.color)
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
