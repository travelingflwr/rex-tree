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
set -eu

repo=travelingflwr/rex-tree
dir=${REXTREE_DIR:-$HOME/.local/bin}
version=latest
plugin=no
while [ $# -gt 0 ]; do
  case $1 in
    --version) version=${2:?--version needs a value}; shift ;;
    --plugin) plugin=yes ;;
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
echo "In a Claude Code session in Rex, type:  ! rextree open"
