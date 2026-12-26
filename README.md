# rex-tree

A live file tree for [Claude Code](https://claude.com/claude-code) and
[Codex](https://github.com/openai/codex), in a Rex pane beside it.

- The files Claude edits shimmer **yellow** and the ones it reads **cyan**,
  and folders open to show them. A dot stays on each file Claude touched in
  the last 15 minutes.
- Git status on every file and folder, with the branch and how far it is
  ahead or behind.
- Press Enter on a file to open it in the place of Claude's pane, like
  neo-tree: Markdown in [rdxt](https://github.com/travelingflwr/rex-doc),
  everything else in your `$EDITOR`. Claude keeps running out of sight and
  comes back when you quit. In nvim, Esc Esc brings Claude back too, and
  nvim keeps your buffers for the next file. Set `REXTREE_OPEN=float` to
  open files in a floating window instead.
- Press `@` to put a file in Claude's prompt as `@path`.
- **Right-click a file, or press `x`, for its menu** in Rex's command
  palette: Quick Look, Reveal in Finder, **Open with** every app that can
  open it (the default first), diff against HEAD, and the paths. Space
  shows a text file in a floating window (in bat), and anything else in
  Quick Look.
- **Beside a shell too.** Opened beside a plain shell, the tree follows its
  `cd`, `i` types a file's path at its prompt, and when you start Claude
  Code or Codex in that shell, the tree takes it up. It closes the moment
  the pane beside it does.
- **It comes back after Rex restarts**, with one line in your shell's
  startup file. See [After a restart](#after-a-restart).
- **Your other agents, Claude Code and Codex, in the tree.** A folder that
  an agent works in shows its state: ◆ needs you, ◐ working, ● done. A ◇
  marks a file another agent edited in the last 15 minutes, so two agents
  don't collide. Press `a` to list every agent and jump to one, in
  whichever session and tab it is, with a tree on its left.
- **Beside Codex too.** Everything here works the same next to Codex: its
  patches and shell commands shimmer, Enter swaps files into its place,
  and the tree closes when Codex exits. With the hook, it opens after
  your first message. See [With Codex](#with-codex).
- It follows `/clear` and `/resume`, and closes when Claude exits. When
  Claude moves to another repo, with `/cd` or a `cd` in a command, the
  tree moves to that repo too (`f` turns following off).
- A Nerd Font icon in its language's color on every file. Set
  `REXTREE_ICONS=mono` for one color, or `REXTREE_ICONS=plain` for fonts
  without Nerd Font icons.

It reads Claude Code's own session files, so Claude needs no extra tools
or prompts. It works on macOS and Linux, including Ubuntu under WSL.

**It follows your Rex theme.** Every color is one of the terminal's own,
so the tree changes with the theme, and it draws agents the way
Plumage, the style of [Gadwall](https://github.com/travelingflwr/gadwall)'s
panel, does: the same five states, each with its shape and color, what wants
you first, and a spinner while an agent works.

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

### Open files in Claude's place

Press Enter on a file and it opens where Claude's pane was, the way
neo-tree opens files beside it. Claude keeps running out of sight.

- **Code** opens in your `$EDITOR`. With nvim, Esc Esc brings Claude back
  and keeps nvim running with your buffers, so the next file you open goes
  to the same nvim. Quitting the editor brings Claude back too.
- **Markdown** opens in [rdxt](https://github.com/travelingflwr/rex-doc)
  (rex-doc), the Markdown reader for Rex. `q` brings back whatever it
  stood in for: Claude, or the nvim you had open. rdxt v0.5.0 or later
  does this; an older rdxt opens in a floating window.
- **Closing the pane** that stands in for Claude also brings Claude back.

Set `REXTREE_OPEN=float` to open files in a floating window instead.

### With nvim

- **The tree follows nvim.** The file nvim shows is bold and underlined in
  the tree, and the tree opens its folders to show it. Saving a file
  refreshes git status.
- **`b`** in the tree switches between Claude and nvim, and the focus stays
  in the tree.
- **`d`** in the tree shows the file's changes against git HEAD, in nvim,
  side by side in a tab of its own: HEAD on the left, your file on the
  right. Made for reviewing what Claude changed. `:tabclose` closes it.
- **`:Claude`** in nvim puts `@file` in Claude's prompt and brings Claude
  back. With a range, such as a visual selection or `:10,20Claude`, it adds
  the lines: `@ui.go (lines 10-20)`.
- **Fresh buffers.** nvim reloads files Claude changed while it waited out
  of sight.
- nvim starts in the tree's folder, so `:e` and pickers work from the
  project root.

### On the left

`rextree open --side left`, or `REXTREE_SIDE=left` in your shell, opens the
tree on Claude's left, like neo-tree. Press `m` in the tree to move it to
the other side at any time. The palette action takes `side = "left"` in
`setup{}`.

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
you're in a Claude Code or Codex pane. `setup{ key = "alt+cmd+e" }` binds a
key too.

### With Codex

From Codex in Rex, `! rextree open` opens the tree the same way. To open it
with every Codex session, add rextree's SessionStart hook to
`~/.codex/hooks.json`:

```sh
rextree setup codex
```

Codex asks you to trust a new hook: open `/hooks` in Codex and trust it.
`rextree setup codex --remove` takes the hook out.

> **The tree opens after your first message, not when Codex starts.**
> Codex only starts its session, and runs its hooks, when you send it
> something. To have the tree sooner, type `rextree open` at Codex's
> prompt before your first message.

The hook takes `REXTREE_SIDE` and rextree's other settings from the
environment Codex started in, so the tree opens on the same side as it
does beside Claude. In nvim, `:Agent` does what `:Claude` does, for any agent.

### The menu

Right-click a file or folder, or press `x`, and its menu opens in Rex's
command palette, where you can type to filter it:

- **Move Claude here**, first on a folder's menu: types `/cd` and the folder
  into Claude's prompt, and the tree follows Claude there. Only when Claude is
  free: while it's working or waiting on you, the tree says so and types
  nothing. Codex has no `/cd`, so it isn't offered beside Codex.
- **Open**, and for Markdown **Read** and **Edit**, as Enter and `e` do.
- **Quick Look** and **Reveal in Finder** on a Mac; **Open in Finder** for a
  folder.
- **Open with** each app that can open the file, as macOS lists them, the
  default marked first and editors next. Zed, Cursor, VS Code and the like
  are on it for any text file or folder, even when macOS doesn't say so.
- **Diff against HEAD** for a changed file, **Mention** in Claude's prompt,
  **Type the path** at the prompt beside the tree, and **Copy** either path.

The palette needs the `rextree_pick` action in
[`rex/rextree.lua`](rex/rextree.lua) (see [the palette](#on-the-left)):
if your copy is older than this release, copy it again and run
`rex config reload`. Without it, or with `REXTREE_MENU=tree`, the menu
shows in the tree's own pane instead.

### Beside a shell

`rextree open` from a plain shell in Rex opens the tree beside it. Rex
tells the tree where the shell goes, so a `cd` in the shell opens the
folder in the tree, or makes it the root when it's outside, at its repo's
top. `i` types the selected file's path at the shell's prompt, quoted and
relative to the shell's folder (`@` does the same beside a shell). Start
Claude Code or Codex in that shell and the tree follows it as if it had
opened beside it; when the agent exits, the tree goes back to the shell.

The tree closes as soon as Rex says the pane beside it closed or its
program exited. Set `REXTREE_EVENTS=0` to stop it listening to Rex's
events.

### After a restart

When Rex restarts, it puts your panes back but starts a plain shell in each
one, so a tree comes back as a shell. Add this to `~/.zshrc` or
`~/.bashrc`:

```sh
eval "$(rextree init zsh)"
```

A pane that was a tree then turns back into one, beside the pane it stood
beside. When that pane is gone, or a new tree already opened beside it, the
leftover pane closes. Other shells pay one quick question to Rex as they
start.

### Check your setup

`rextree doctor` checks Rex, the palette actions, the Claude Code plugin,
Codex's hook, the restart line, rdxt, your editor, git and Quick Look, and
says how to fix what's missing. `rextree doctor --json` prints the same for
scripts.

A tree that opens narrower than 30 columns widens itself when the pane
beside it can spare the room; set `REXTREE_MIN_WIDTH` for another width.

### Easter eggs

There are a few, from films and books, and they stay out of the way: never
over something that wants you. `REXTREE_EGGS=0` turns them off. One hint:
↑↑↓↓←→←→BA.

## Keys

| Key | Does |
| --- | --- |
| `↑` `↓` `j` `k` | move |
| `→` `←` `l` `h` | open or close a folder |
| Enter, double-click | open the file in Claude's place |
| `e` | edit in `$EDITOR` |
| `x`, right-click | the menu: open with any app, Quick Look, Reveal in Finder, diff, paths |
| Space | preview: text and code in a floating window (bat, or less; `q` closes it), anything else in Quick Look |
| `o` | open in the default app (the Windows app under WSL) |
| `@` | mention the file in Claude's prompt |
| `i` | type the path at the prompt beside the tree, quoted for a shell |
| `a` | list your other agents: Enter goes to one, `i` marks a done one read |
| `y` `Y` | copy the relative or full path |
| `/` | find a file by name |
| `.` | show or hide dotfiles |
| `f` | follow Claude: open the folders it works in |
| `c` | close every folder |
| `?` | all the keys |
| `b` | switch between Claude and nvim |
| `d` | diff against git HEAD, in nvim |
| `m` | move the tree to Claude's other side |
| Esc Esc, in nvim | bring Claude back; nvim keeps your buffers |
| `:Claude`, in nvim | put `@file` (and a range's lines) in Claude's prompt |
| `q` | quit. While a file has Claude's place, press `q` twice: one stray `q` meant for nvim or rdxt won't close the tree |

### Your other agents

Every Claude Code and Codex session running in Rex, in any session or tab,
shows in the tree:

- **On folders.** A folder an agent works in shows the agent's state: ◆
  needs you, ✖ trouble, ◐ working (it spins), ● done, ○ idle. A closed folder shows the
  state of the agents inside it, the one that most needs you first. The
  line under the branch counts the agents in the tree.
- **On files.** ◇ marks a file another agent edited in the last 15 minutes,
  wherever that agent works, and the footer names the agent when you
  select the file. A tree opened higher up, such as `rextree ~/Projects`,
  becomes a map of every agent.
- **`a` lists them**, those in this tree first. Enter goes to the agent: its
  session and tab come to the front in the Rex app you use the tree from,
  and a tree opens on its left if it has none. `i` marks a done agent as
  read, so it shows as idle. An agent says it's done when its turn ends but
  never that you read the result, so a day later the tree counts it idle
  anyway.
- **agentpad's text chat counts as Claude.** `agentpad chat --text` shows here
  like any Claude Code, and the Open File Tree command opens a tree beside it
  that follows its files. It has no prompt for `/cd`, so moving it to a folder
  isn't offered.

`rextree agents` prints the same list as JSON, for scripts.
For the same list on your phone, as a widget, see
[rex-agent-feed](https://github.com/travelingflwr/rex-agent-feed).

## How it works

`rextree open` walks up from its own process to the Claude Code that ran
it and reads `~/.claude/sessions/<pid>.json` for the session. The tree then
reads that session's transcript as it grows, and picks out the files that
Read, Edit, Write, Grep and Glob calls name, and the paths in Bash
commands. It splits Claude's pane with `rex split`, using `REX_BLOCK`.
A file opens in a new pane that takes the place of Claude's
(`session.move_block`), and Claude's pane leaves the window still running
(`session.detach_block`). The editor runs under `rextree hold`, which puts
Claude back when it exits or its pane closes. nvim starts with `--listen`,
so the next file goes to the same nvim, and maps Esc Esc to `rextree back`.
A small Lua file it loads at start tells the tree, through a file, which
buffer nvim shows and when it saves, and adds `:Claude`, which runs
`rextree mention`.
Markdown opens with `rdxt open --in-place-of`, which does the same.

For the other agents, one Lua script run with `rex do` reads every pane's
program status (the OSC 7501 reports Claude Code and Codex send), its
foreground process and its title, about every two seconds. Claude Code's
transcripts come from `~/.claude/sessions/<pid>.json`, as above. Codex
doesn't say which transcript is whose, so the tree takes the one a
`codex resume` names, or else the newest one started in the agent's folder,
and reads the files its patches add, change or delete, and that its shell
commands write with `>` or `sed -i`. Going to an agent moves Rex's focus
and asks the app, with `client.perform`, to show that session's tab.
Marking one read writes the idle report to the agent's terminal, where Rex
reads it like the agent's own.

Beside Codex, the tree follows the Codex process in the pane and reads its
rollout in `~/.codex/sessions` for the files its patches touch and the
paths its shell commands name. Codex runs hooks in its app server, not in
your pane, and the server keeps the Rex variables of whichever pane started
it, so `rextree hook codex` asks Rex for the Codex panes in the session's
folder and takes the one without a tree that most recently started working.
It leaves the rollout's path beside the tree's state, so the tree follows
`/new` and `/resume` too.

**Other agents** plug in the same way: a type in `host.go` that finds the
agent's process and reads its transcript, and a hook or a palette action
that runs `rextree open`. Without one, `rextree open --block BLOCK DIR`
opens a tree beside any pane: it shows git status and other agents' marks,
and closes with the pane's program when given `--agent-pid`.

When a program in a Rex pane, such as T3 Code, starts Claude without
Rex's environment, rextree finds `REX_BLOCK` on a parent process (Linux and
WSL).

## Thanks

The menu in the palette, following a shell's `cd`, Quick Look, `doctor`
and coming back after a restart come from
[rex-files](https://github.com/kelvin-lc/rex-files) by kelvin-lc.

Inspired by [claude-code-filetree](https://github.com/data-goblin/claude-code-filetree)
by Kurt Buhler, a file tree that lives inside Claude Code itself.

## License

MIT
