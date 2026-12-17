#!/bin/sh
# Release rextree: build for macOS and Linux (Ubuntu and WSL), publish a GitHub release, and
# update the Homebrew formula in travelingflwr/homebrew-tap.
#
# Usage: scripts/release.sh v0.1.0 [notes-file]
set -eu

version=${1:?usage: scripts/release.sh vX.Y.Z [notes-file]}
notes=${2:-}
case $version in v[0-9]*) ;; *) echo "version must look like v0.1.0" >&2; exit 2 ;; esac
plain=${version#v}
repo=travelingflwr/rex-tree
tap=travelingflwr/homebrew-tap
root=$(cd "$(dirname "$0")/.." && pwd)
dist="$root/dist/$version"

cd "$root"
if [ -n "$(git status --porcelain)" ]; then
  echo "commit your changes first" >&2
  exit 1
fi
go vet ./...
go test ./...

rm -rf "$dist"
mkdir -p "$dist"
for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
  os=${target%/*}
  arch=${target#*/}
  # No version in the name, so .../releases/latest/download/NAME always works.
  name="rextree_${os}_${arch}"
  stage="$dist/$name"
  mkdir -p "$stage"
  GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "$stage/rextree" .
  cp LICENSE README.md rex/rextree.lua "$stage/"
  # Files at the top, so `tar -xz -C ~/.local/bin rextree` installs it.
  tar -C "$stage" -czf "$dist/$name.tar.gz" rextree rextree.lua LICENSE README.md
  rm -rf "$stage"
  echo "built $name.tar.gz"
done
(cd "$dist" && shasum -a 256 ./*.tar.gz | sed 's| \./| |' > checksums.txt)

git tag -a "$version" -m "rextree $version"
git push origin "$version"
if [ -n "$notes" ]; then
  gh release create "$version" "$dist"/*.tar.gz "$dist/checksums.txt" --repo "$repo" --title "rextree $version" --notes-file "$notes"
else
  gh release create "$version" "$dist"/*.tar.gz "$dist/checksums.txt" --repo "$repo" --title "rextree $version" --generate-notes
fi

# The Homebrew formula.
sum() { grep "rextree_$1.tar.gz" "$dist/checksums.txt" | cut -d' ' -f1; }
url="https://github.com/$repo/releases/download/$version"
formula=$(cat <<EOF
class Rextree < Formula
  desc "Live file tree for Claude Code and Codex in a Rex pane"
  homepage "https://github.com/$repo"
  version "$plain"
  license "MIT"

  on_macos do
    on_arm do
      url "$url/rextree_darwin_arm64.tar.gz"
      sha256 "$(sum darwin_arm64)"
    end
    on_intel do
      url "$url/rextree_darwin_amd64.tar.gz"
      sha256 "$(sum darwin_amd64)"
    end
  end

  on_linux do
    on_arm do
      url "$url/rextree_linux_arm64.tar.gz"
      sha256 "$(sum linux_arm64)"
    end
    on_intel do
      url "$url/rextree_linux_amd64.tar.gz"
      sha256 "$(sum linux_amd64)"
    end
  end

  def install
    bin.install "rextree"
    pkgshare.install "rextree.lua"
  end

  def caveats
    <<~EOS
      In a Claude Code or Codex session in Rex, type:  ! rextree open
      To open it with every session, add the plugin:
        claude plugin marketplace add travelingflwr/rex-tree
        claude plugin install rextree@rex-tree
      For Codex, add its SessionStart hook, then trust it in /hooks in Codex:
        rextree setup codex
      To add "Open File Tree" to the Rex command palette, copy
      #{opt_pkgshare}/rextree.lua into ~/.config/rex/ and add to init.lua:
        pcall(function() require("rextree").setup{} end)
    EOS
  end

  test do
    assert_match "rextree $version", shell_output("#{bin}/rextree --version")
  end
end
EOF
)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
gh repo clone "$tap" "$work/tap" -- --quiet
mkdir -p "$work/tap/Formula"
printf '%s\n' "$formula" > "$work/tap/Formula/rextree.rb"
cd "$work/tap"
git add Formula/rextree.rb
git commit -qm "rextree $version"
git push -q
cd "$root"
echo "released $version: https://github.com/$repo/releases/tag/$version"
