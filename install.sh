#!/bin/sh
# Install or update rextree: a live file tree for Claude Code in a Rex pane.
#
#   curl -fsSL https://raw.githubusercontent.com/travelingflwr/rex-tree/main/install.sh | sh
#
# Run it again, or `rextree update`, to update. It installs the latest
# release for macOS or Linux (Ubuntu and WSL included) into ~/.local/bin,
# or REXTREE_DIR. Options, after `sh -s --` when piped:
#   --version vX.Y.Z   install that release instead of the latest
#   --plugin           also add the Claude Code plugin that opens the tree
#                      with every session
#   --palette          also add "Open File Tree" to Rex's command palette
#                      (puts rextree.lua beside Rex's init.lua and loads it)
set -eu

repo=travelingflwr/rex-tree
dir=${REXTREE_DIR:-$HOME/.local/bin}
version=latest
plugin=no
palette=no
while [ $# -gt 0 ]; do
  case $1 in
    --version) version=${2:?--version needs a value}; shift ;;
    --plugin) plugin=yes ;;
    --palette) palette=yes ;;
    *) echo "install.sh: unknown option $1" >&2; exit 2 ;;
  esac
  shift
done

case $(uname -s) in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) echo "rextree runs on macOS and Linux (use Ubuntu under WSL on Windows)" >&2; exit 1 ;;
esac
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) echo "rextree has no build for $(uname -m)" >&2; exit 1 ;;
esac

if [ -n "${REXTREE_URL:-}" ]; then
  base=$REXTREE_URL # a folder of release files, for testing
elif [ "$version" = latest ]; then
  base="https://github.com/$repo/releases/latest/download"
else
  base="https://github.com/$repo/releases/download/$version"
fi
name="rextree_${os}_${arch}.tar.gz"

if command -v curl >/dev/null 2>&1; then
  get() { curl -fsSL "$1" -o "$2"; }
elif command -v wget >/dev/null 2>&1; then
  get() { wget -qO "$2" "$1"; }
else
  echo "install.sh needs curl or wget" >&2
  exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
echo "Downloading $name ($version)..."
get "$base/$name" "$work/$name"
get "$base/checksums.txt" "$work/checksums.txt"

want=$(grep " $name\$" "$work/checksums.txt" | cut -d' ' -f1)
if command -v sha256sum >/dev/null 2>&1; then
  have=$(sha256sum "$work/$name" | cut -d' ' -f1)
else
  have=$(shasum -a 256 "$work/$name" | cut -d' ' -f1)
fi
if [ -z "$want" ] || [ "$want" != "$have" ]; then
  echo "The download's checksum doesn't match; nothing was installed." >&2
  exit 1
fi

tar -xzf "$work/$name" -C "$work" rextree
tar -xzf "$work/$name" -C "$work" rextree.lua 2>/dev/null || true # older releases lack it
mkdir -p "$dir"
old=""
[ -x "$dir/rextree" ] && old=$("$dir/rextree" --version 2>/dev/null || true)
# Move into place, so a tree that's open keeps running the old file.
cp "$work/rextree" "$dir/rextree.new"
chmod 755 "$dir/rextree.new"
mv -f "$dir/rextree.new" "$dir/rextree"
new=$("$dir/rextree" --version)
if [ -n "$old" ] && [ "$old" != "$new" ]; then
  echo "Updated $old -> $new in $dir"
else
  echo "Installed $new in $dir"
fi

if brew_bin=$(command -v brew 2>/dev/null) && "$brew_bin" list rextree >/dev/null 2>&1; then
  echo "Note: Homebrew has rextree too; 'brew upgrade rextree' updates that one."
fi
case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "Add $dir to your PATH, for example: echo 'export PATH=\"$dir:\$PATH\"' >> ~/.bashrc" ;;
esac

if [ "$plugin" = yes ]; then
  if command -v claude >/dev/null 2>&1; then
    claude plugin marketplace add "$repo" || true
    claude plugin install rextree@rex-tree
  else
    echo "Claude Code isn't on PATH, so the plugin wasn't added."
  fi
fi
# The command palette action. Rex reads init.lua from REX_CONFIG, or from
# rex/init.lua in XDG_CONFIG_HOME or ~/.config; `rex config check` knows.
rex_init=""
if command -v rex >/dev/null 2>&1; then
  rex_init=$(rex config check 2>/dev/null | sed -n 's/^path: //p' | head -n 1)
fi
[ -n "$rex_init" ] || rex_init=${REX_CONFIG:-${XDG_CONFIG_HOME:-$HOME/.config}/rex/init.lua}
rex_dir=$(dirname "$rex_init")
lua="$rex_dir/rextree.lua"
if [ -f "$work/rextree.lua" ] && { [ "$palette" = yes ] || { [ -f "$lua" ] && [ ! -L "$lua" ]; }; }; then
  # A copy that's there already is kept up to date; a link is someone's checkout.
  if [ ! -L "$lua" ]; then
    mkdir -p "$rex_dir"
    cp "$work/rextree.lua" "$lua.new"
    mv -f "$lua.new" "$lua"
  fi
  if [ "$palette" = yes ]; then
    if [ -f "$rex_init" ] && grep -q 'require("rextree")' "$rex_init"; then
      echo "Rex's init.lua loads rextree already."
    else
      {
        echo ""
        echo "-- rextree: \"Open File Tree\" in the command palette (added by rextree's install.sh)"
        echo "pcall(function() require(\"rextree\").setup{ bin = \"$dir/rextree\" } end)"
      } >> "$rex_init"
      echo "Added Open File Tree to Rex's command palette ($rex_init)."
    fi
    if command -v rex >/dev/null 2>&1 && rex config reload >/dev/null 2>&1; then
      echo "Reloaded Rex's config."
    else
      echo "Run 'rex config reload' (or restart Rex) to load it."
    fi
  fi
elif [ "$palette" = yes ]; then
  echo "This release of rextree doesn't include the command palette action; try again after the next release." >&2
fi

echo "In a Claude Code session in Rex, type:  ! rextree open"
[ "$palette" = yes ] && echo "Or pick Open File Tree in Rex's command palette while you're in that pane."
exit 0
