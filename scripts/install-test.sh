#!/bin/bash
# Copyright 2026 Han Li and contributors
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#   http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

set -eu

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMP_ROOT="$(mktemp -d)"
trap 'rm -rf "$TMP_ROOT"' EXIT

BIN_DIR="$TMP_ROOT/bin"
HOME_DIR="$TMP_ROOT/home"
PREFIX_DIR="$TMP_ROOT/prefix"
WORK_DIR="$TMP_ROOT/work"
mkdir -p "$BIN_DIR" "$HOME_DIR" "$PREFIX_DIR" "$WORK_DIR"

cat >"$BIN_DIR/curl" <<'EOF'
#!/bin/bash
set -eu
printf '%s\n' "$@" >> "$VFOX_TEST_ARGS_FILE"
if [ -z "${VFOX_TEST_RELEASE_DIR:-}" ]; then
  printf '{}\n'
  exit 0
fi
url="${!#}"
file="$VFOX_TEST_RELEASE_DIR/${url##*/}"
if [ ! -f "$file" ]; then
  case "${0##*/} $1" in
    wget* | "curl -f"*) exit 8 ;;
  esac
  file="$VFOX_TEST_RELEASE_DIR/not-found"
fi
case "$1" in
  -LO | http*) cat "$file" >"${url##*/}" ;;
  *) cat "$file" ;;
esac
EOF

cp "$BIN_DIR/curl" "$BIN_DIR/wget"
chmod +x "$BIN_DIR/curl" "$BIN_DIR/wget"

run_installer() {
  local args_file="$1"
  shift
  : >"$args_file"
  (
    cd "$WORK_DIR"
    HOME="$HOME_DIR" \
      PREFIX="$PREFIX_DIR" \
      PATH="$BIN_DIR:$PATH" \
      GITHUB_TOKEN="dummy-token" \
      VFOX_TEST_ARGS_FILE="$args_file" \
      bash "$REPO_ROOT/install.sh" --user "$@" >/dev/null 2>&1
  ) || true
}

fail() {
  echo "install-test.sh: $*" >&2
  exit 1
}

DEFAULT_ARGS="$TMP_ROOT/default.args"
run_installer "$DEFAULT_ARGS"
grep -Fxq "Authorization: Bearer dummy-token" "$DEFAULT_ARGS" || fail "default run missing Authorization header"
grep -Fxq "https://api.github.com/repos/version-fox/vfox/releases/latest" "$DEFAULT_ARGS" || fail "default run missing api.github.com URL"

MIRROR_ARGS="$TMP_ROOT/mirror.args"
run_installer "$MIRROR_ARGS" --vfox-installer-github-base-url=https://gh-proxy.org/https://github.com
grep -Fxq "https://gh-proxy.org/https://api.github.com/repos/version-fox/vfox/releases/latest" "$MIRROR_ARGS" || fail "mirror run did not query mirror API URL"
if grep -qi "authorization" "$MIRROR_ARGS"; then
  fail "mirror run unexpectedly sent Authorization header"
fi
if grep -Fq "dummy-token" "$MIRROR_ARGS"; then
  fail "mirror run leaked GITHUB_TOKEN in arguments"
fi

MIRROR_VERSION_ARGS="$TMP_ROOT/mirror-version.args"
run_installer "$MIRROR_VERSION_ARGS" --version 1.0.0 --vfox-installer-github-base-url=https://gh-proxy.org/https://github.com
grep -Fxq "https://gh-proxy.org/https://api.github.com/repos/version-fox/vfox/releases/tags/v1.0.0" "$MIRROR_VERSION_ARGS" || fail "mirror --version run did not query mirror tag URL"
if grep -qi "authorization" "$MIRROR_VERSION_ARGS"; then
  fail "mirror --version run unexpectedly sent Authorization header"
fi
if grep -Fq "dummy-token" "$MIRROR_VERSION_ARGS"; then
  fail "mirror --version run leaked GITHUB_TOKEN in arguments"
fi

HOST_MIRROR_ARGS="$TMP_ROOT/host-mirror.args"
run_installer "$HOST_MIRROR_ARGS" --vfox-installer-github-base-url=https://kkgithub.com
grep -Eq '^https://kkgithub\.com/' "$HOST_MIRROR_ARGS" || fail "host mirror run did not keep https://kkgithub.com/ API URL"
grep -Fxq "https://kkgithub.com/repos/version-fox/vfox/releases/latest" "$HOST_MIRROR_ARGS" || fail "host mirror run did not query host mirror latest URL"
if grep -Fq "kkapi.github.com" "$HOST_MIRROR_ARGS"; then
  fail "host mirror run unexpectedly rewrote host to kkapi.github.com"
fi
if grep -qi "authorization" "$HOST_MIRROR_ARGS"; then
  fail "host mirror run unexpectedly sent Authorization header"
fi
if grep -Fq "dummy-token" "$HOST_MIRROR_ARGS"; then
  fail "host mirror run leaked GITHUB_TOKEN in arguments"
fi

# The rest installs from a release directory that the stubs serve, with a PATH
# that holds only the tools of each case.
TAR_FILE="vfox_9.9.9_linux_x86_64.tar.gz"
RELEASE_DIR="$TMP_ROOT/release"
INSTALL_LOG="$TMP_ROOT/install.log"
mkdir -p "$RELEASE_DIR" "$TMP_ROOT/pack/${TAR_FILE%.tar.gz}" "$TMP_ROOT/tools"
echo '{"tag_name": "v9.9.9"}' >"$RELEASE_DIR/latest"
echo "Not Found" >"$RELEASE_DIR/not-found"
echo "new vfox" >"$TMP_ROOT/pack/${TAR_FILE%.tar.gz}/vfox"
tar -czf "$RELEASE_DIR/$TAR_FILE" -C "$TMP_ROOT/pack" "${TAR_FILE%.tar.gz}"
SHA256SUM="$(command -v sha256sum)"
DIGEST="$("$SHA256SUM" "$RELEASE_DIR/$TAR_FILE" | cut -d ' ' -f 1)"
OTHER_DIGEST="$(printf '%064d' 0)"

for tool in bash cat cut grep gzip mkdir mv rm sed tar tr; do
  ln -s "$(command -v "$tool")" "$TMP_ROOT/tools/$tool"
done
cat >"$TMP_ROOT/tools/uname" <<'EOF'
#!/bin/bash
[ "$1" = "-s" ] && echo Linux || echo x86_64
EOF
cat >"$TMP_ROOT/shasum" <<'EOF'
#!/bin/bash
[ "$1 $2" = "-a 256" ] && exec "$VFOX_TEST_SHA256SUM" "$3"
EOF
chmod +x "$TMP_ROOT/tools/uname" "$TMP_ROOT/shasum"

# install_release <case> [<tool>...] sets CASE_DIR and returns the installer's status.
install_release() {
  CASE_DIR="$TMP_ROOT/$1"
  shift
  mkdir -p "$CASE_DIR/work"
  cp -R "$TMP_ROOT/tools" "$CASE_DIR/bin"
  ln -s "$@" "$CASE_DIR/bin/"
  (
    cd "$CASE_DIR/work"
    HOME="$CASE_DIR/home" \
      PATH="$CASE_DIR/bin" \
      GITHUB_TOKEN="" \
      VFOX_TEST_ARGS_FILE="$CASE_DIR/args" \
      VFOX_TEST_RELEASE_DIR="$RELEASE_DIR" \
      VFOX_TEST_SHA256SUM="$SHA256SUM" \
      bash "$REPO_ROOT/install.sh" --user >"$INSTALL_LOG" 2>&1
  )
}

expect_installed() {
  install_release "$@" || fail "$1: installer failed: $(cat "$INSTALL_LOG")"
  [ "$(cat "$CASE_DIR/home/.local/bin/vfox")" = "new vfox" ] || fail "$1: vfox was not installed"
}

expect_refused() {
  if install_release "$@"; then
    fail "$1: installer accepted the archive"
  fi
  [ ! -e "$CASE_DIR/home" ] || fail "$1: installer touched the install directory"
  [ -z "$(ls -A "$CASE_DIR/work")" ] || fail "$1: installer left files behind"
}

expect_log() {
  grep -Fq "$1" "$INSTALL_LOG" || fail "installer output lacks '$1': $(cat "$INSTALL_LOG")"
}

printf '%s  %s\n' "$OTHER_DIGEST" "other.tar.gz" "$DIGEST" "$TAR_FILE" >"$RELEASE_DIR/checksums.txt"
expect_installed curl-sha256sum "$BIN_DIR/curl" "$SHA256SUM"
expect_installed wget-shasum "$BIN_DIR/wget" "$TMP_ROOT/shasum"

printf '%s *%s\n' "$DIGEST" "$TAR_FILE" >"$RELEASE_DIR/checksums.txt"
expect_installed binary-mode "$BIN_DIR/curl" "$SHA256SUM"

printf '%s  %s\n' "$(echo "$DIGEST" | tr '[:lower:]' '[:upper:]')" "$TAR_FILE" >"$RELEASE_DIR/checksums.txt"
expect_installed upper-case-digest "$BIN_DIR/curl" "$SHA256SUM"

printf '%s  %s\r\n' "$OTHER_DIGEST" "other.tar.gz" "$DIGEST" "$TAR_FILE" >"$RELEASE_DIR/checksums.txt"
expect_installed crlf "$BIN_DIR/curl" "$SHA256SUM"

printf '%s  %s\n' "$OTHER_DIGEST" "$TAR_FILE" >"$RELEASE_DIR/checksums.txt"
expect_refused tampered-archive "$BIN_DIR/curl" "$SHA256SUM"
expect_log "$TAR_FILE does not match"
expect_log "$OTHER_DIGEST"
expect_log "$DIGEST"

expect_refused no-sha256-tool "$BIN_DIR/curl"
expect_log "Neither sha256sum nor shasum was found"

printf '%s  %s\n' "$DIGEST" "$TAR_FILE.sig" >"$RELEASE_DIR/checksums.txt"
expect_refused missing-line "$BIN_DIR/curl" "$SHA256SUM"
expect_log "No checksum for $TAR_FILE"

rm "$RELEASE_DIR/checksums.txt"
for downloader in curl wget; do
  expect_refused "missing-checksums-$downloader" "$BIN_DIR/$downloader" "$SHA256SUM"
  expect_log "Failed to download https://github.com/version-fox/vfox/releases/download/v9.9.9/checksums.txt"
done
