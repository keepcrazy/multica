#!/usr/bin/env bash
set -euo pipefail

script=$(cd "$(dirname "$0")" && pwd)/install-dsh-linux.sh
fixture=$(mktemp -d)
trap 'rm -rf -- "${fixture:?}"' EXIT
export HOME="$fixture/home" PATH="$fixture/bin:$PATH" fixture
mkdir -p "$HOME" "$fixture/bin"

cat > "$fixture/bin/uname" <<'EOF'
#!/bin/sh
if [ "${1:-}" = -m ]; then echo "${TEST_ARCH:-x86_64}"; else echo "${TEST_OS:-Linux}"; fi
EOF
cat > "$fixture/bin/curl" <<'EOF'
#!/bin/sh
set -eu
test "$1" = -fsSL && test "$3" = -o
case "$2" in
  https://github.com/keepcrazy/multica/releases/download/dsh-v0.19.2/multica-linux-amd64.tar.gz*) cp "$fixture/${2##*/}" "$4" ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$fixture/bin/"*

asset=multica-linux-amd64.tar.gz
printf '#!/bin/sh\necho custom-multica\n' > "$fixture/multica"
(cd "$fixture" && tar -czf "$asset" multica && { sha256sum "$asset" 2>/dev/null || shasum -a 256 "$asset"; } > "$asset.sha256")

if TEST_OS=Darwin bash "$script"; then exit 1; fi
if TEST_ARCH=aarch64 bash "$script"; then exit 1; fi
bash "$script"
cli="$HOME/.local/share/multica-dsh/dsh-v0.19.2/multica"
[[ $("$cli") == custom-multica ]]

printf 'tampered\n' > "$fixture/$asset"
if bash "$script"; then exit 1; fi
[[ $("$cli") == custom-multica ]]
echo 'install-dsh-linux tests passed'
