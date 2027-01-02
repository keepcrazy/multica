#!/usr/bin/env bash
# Upload alongside multica-linux-amd64.tar.gz and its .sha256 file.
set -euo pipefail

if [[ $(uname -s) != Linux ]] || [[ $(uname -m) != x86_64 ]]; then
  echo 'This installer requires Linux on x86_64 (amd64).' >&2
  exit 1
fi

release=dsh-v0.19.2
base="https://github.com/keepcrazy/multica/releases/download/$release"
asset=multica-linux-amd64.tar.gz
dir="$HOME/.local/share/multica-dsh/$release"
mkdir -p "$dir"
tmp=$(mktemp -d "$dir/.install.XXXXXX")
trap 'rm -f "$tmp/$asset" "$tmp/$asset.sha256" "$tmp/multica"; rmdir "$tmp"' EXIT

curl -fsSL "$base/$asset" -o "$tmp/$asset"
curl -fsSL "$base/$asset.sha256" -o "$tmp/$asset.sha256"
read -r expected _ < "$tmp/$asset.sha256"
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum < "$tmp/$asset")
else
  actual=$(shasum -a 256 < "$tmp/$asset")
fi
if [[ ${actual%% *} != "$expected" ]]; then
  echo 'Multica download checksum did not match.' >&2
  exit 1
fi
tar -xOzf "$tmp/$asset" multica > "$tmp/multica"
chmod 755 "$tmp/multica"
mv -f "$tmp/multica" "$dir/multica"
printf 'Installed %s\n' "$dir/multica"
