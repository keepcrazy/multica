#!/usr/bin/env bash
# Upload alongside multica-darwin-arm64.tar.gz and its .sha256 file.
set -euo pipefail

if [[ $(uname -s) != Darwin ]] || [[ $(sysctl -n hw.optional.arm64 2>/dev/null) != 1 ]]; then
  echo 'This installer requires a Mac with Apple silicon.' >&2
  exit 1
fi

release=dsh-v0.19.2
base="https://github.com/keepcrazy/multica/releases/download/$release"
asset=multica-darwin-arm64.tar.gz
dir="$HOME/.local/share/multica-dsh/$release"
mkdir -p "$dir"
tmp=$(mktemp -d "$dir/.install.XXXXXX")
trap 'rm -f "$tmp/$asset" "$tmp/$asset.sha256" "$tmp/multica"; rmdir "$tmp"' EXIT

curl -fsSL "$base/$asset" -o "$tmp/$asset"
curl -fsSL "$base/$asset.sha256" -o "$tmp/$asset.sha256"
read -r expected _ < "$tmp/$asset.sha256"
actual=$(shasum -a 256 < "$tmp/$asset")
if [[ ${actual%% *} != "$expected" ]]; then
  echo 'Multica download checksum did not match.' >&2
  exit 1
fi
tar -xOzf "$tmp/$asset" multica > "$tmp/multica"
chmod 755 "$tmp/multica"
mv -f "$tmp/multica" "$dir/multica"
printf 'Installed %s\n' "$dir/multica"
