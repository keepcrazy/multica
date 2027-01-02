#!/usr/bin/env bash
set -euo pipefail

script=$(cd "$(dirname "$0")" && pwd)/install-dsh-macos.sh
fixture=$(mktemp -d)
trap 'rm -rf -- "${fixture:?}"' EXIT
export HOME="$fixture/home" PATH="$fixture/bin:$PATH" fixture
mkdir -p "$HOME" "$fixture/bin"

cat > "$fixture/bin/uname" <<'EOF'
#!/bin/sh
echo "${TEST_OS:-Darwin}"
EOF
cat > "$fixture/bin/sysctl" <<'EOF'
#!/bin/sh
echo 1
EOF
cat > "$fixture/bin/curl" <<'EOF'
#!/bin/sh
set -eu
test "$1" = -fsSL && test "$3" = -o
case "$2" in
  https://github.com/keepcrazy/multica/releases/download/dsh-v0.19.2/multica-darwin-arm64.tar.gz*) cp "$fixture/${2##*/}" "$4" ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$fixture/bin/"*

asset=multica-darwin-arm64.tar.gz
printf '#!/bin/sh\necho custom-multica\n' > "$fixture/multica"
(cd "$fixture" && tar -czf "$asset" multica && shasum -a 256 "$asset" > "$asset.sha256")

if TEST_OS=Linux bash "$script"; then exit 1; fi
bash "$script"
cli="$HOME/.local/share/multica-dsh/dsh-v0.19.2/multica"
[[ $("$cli") == custom-multica ]]

printf 'tampered\n' > "$fixture/$asset"
if bash "$script"; then exit 1; fi
[[ $("$cli") == custom-multica ]]
