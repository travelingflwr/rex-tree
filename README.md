# rex-tree

A live file tree for [Claude Code](https://claude.com/claude-code), in a
Rex pane beside it.

- The files Claude edits shimmer **orange** and the ones it reads **purple**,
  and folders open to show them. A dot stays on each file Claude touched in
  the last 15 minutes.
- Git status on every file and folder, with the branch and how far it is
  ahead or behind.
- Press Enter on a file to open it in a floating Rex window: Markdown in
  [rdxt](https://github.com/travelingflwr/rex-doc), everything else in
  your `$EDITOR`.
- Press `@` to put a file in Claude's prompt as `@path`.
- It follows `/clear` and `/resume`, and closes when Claude exits.
- A Nerd Font icon in its language's color on every file. Set
  `REXTREE_ICONS=mono` for one color, or `REXTREE_ICONS=plain` for fonts
  without Nerd Font icons.

It reads Claude Code's own session files, so Claude needs no extra tools
or prompts. It works on macOS and Linux, including Ubuntu under WSL.

## Install

**macOS or Linux, including Ubuntu under WSL:**

```sh
curl -fsSL https://raw.githubusercontent.com/travelingflwr/rex-tree/main/install.sh | sh
```

It installs the latest release into `~/.local/bin` (set `REXTREE_DIR` for
another folder) and checks the download's checksum. Add `-s -- --plugin`
after `sh` to also add the Claude Code plugin (see below).

**Homebrew:**

```sh
brew trust travelingflwr/tap   # newer Homebrew asks you to trust a tap first
brew install travelingflwr/tap/rextree
```

**From source:** `go install github.com/travelingflwr/rex-tree@latest`

## Update

```sh
rextree update
```

It runs the install script again. Trees that are open keep running until
you close them; the next one uses the new version. With Homebrew, use
`brew upgrade rextree`.

## Use

From a Claude Code session in Rex, type:

```text
! rextree open
```

The tree opens on the right of Claude's pane without taking the focus.

**To open it with every session**, add the plugin. It adds a SessionStart
hook that runs `rextree hook`:

```sh
claude plugin marketplace add travelingflwr/rex-tree
claude plugin install rextree@rex-tree
```

Set `REXTREE_AUTO=0` to stop the hook for a while without removing it.

**To open it from the command palette**, run the install script with
`--palette`:

```sh
curl -fsSL https://raw.githubusercontent.com/travelingflwr/rex-tree/main/install.sh | sh -s -- --palette
```

Or copy [`rex/rextree.lua`](rex/rextree.lua) into `~/.config/rex/` and add
this to `~/.config/rex/init.lua`:

```lua
pcall(function() require("rextree").setup{} end)
```

Run `rex config reload`, then pick **Open File Tree** in the palette while
you're in a Claude Code pane. `setup{ key = "alt+cmd+e" }` binds a key too.

## Keys

| Key | Does |
| --- | --- |
| `↑` `↓` `j` `k` | move |
| `→` `←` `l` `h` | open or close a folder |
| Enter, double-click | open the file |
| `e` | edit in `$EDITOR` |
| `o` | open in the default app (the Windows app under WSL) |
| `@` | mention the file in Claude's prompt |
| `y` `Y` | copy the relative or full path |
| `/` | find a file by name |
| `.` | show or hide dotfiles |
| `f` | follow Claude: open the folders it works in |
| `c` | close every folder |
| `?` | all the keys |
| `q` | quit |

## How it works

`rextree open` walks up from its own process to the Claude Code that ran
it and reads `~/.claude/sessions/<pid>.json` for the session. The tree then
reads that session's transcript as it grows, and picks out the files that
Read, Edit, Write, Grep and Glob calls name, and the paths in Bash
commands. It splits Claude's pane with `rex split`, using `REX_BLOCK`.
When a program in a Rex pane, such as T3 Code, starts Claude without
Rex's environment, rextree finds `REX_BLOCK` on a parent process (Linux and
WSL).

## Thanks

Inspired by [claude-code-filetree](https://github.com/data-goblin/claude-code-filetree)
by Kurt Buhler, a file tree that lives inside Claude Code itself.

## License

MIT
