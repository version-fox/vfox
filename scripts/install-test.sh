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
printf '{}\n'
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

# From here on curl knows one release, with the assets that .goreleaser.yaml
# builds, and answers like GitHub for any other: with -f it fails and writes no
# file, without it saves the body of the error under the asset's name. It logs
# the assets it is asked for.
RELEASE_DIR="$TMP_ROOT/release"
RELEASE_BIN_DIR="$TMP_ROOT/release-bin"
mkdir -p "$RELEASE_DIR" "$RELEASE_BIN_DIR"
for platform in linux_aarch64 linux_armv7 linux_i386 linux_loong64 linux_x86_64 macos_aarch64 macos_x86_64; do
  mkdir "$RELEASE_DIR/vfox_9.9.9_$platform"
  echo "$platform" >"$RELEASE_DIR/vfox_9.9.9_$platform/vfox"
  tar -C "$RELEASE_DIR" -czf "$RELEASE_DIR/vfox_9.9.9_$platform.tar.gz" "vfox_9.9.9_$platform"
done
(
  cd "$RELEASE_DIR"
  sha256sum ./*.tar.gz | sed "s|  ./|  |" >checksums.txt
)

cat >"$RELEASE_BIN_DIR/curl" <<'EOF'
#!/bin/bash
set -eu
url="${*: -1}"
case "$url" in
  */releases/latest) echo '  "tag_name": "v9.9.9",' ;;
  */checksums.txt) cat "$VFOX_TEST_RELEASE_DIR/checksums.txt" ;;
  */releases/download/*)
    printf '%s\n' "${url##*/}" >>"$VFOX_TEST_DOWNLOADS_FILE"
    if [ "${VFOX_TEST_NO_ASSETS:-}" != 1 ] && [ -f "$VFOX_TEST_RELEASE_DIR/${url##*/}" ]; then
      cp "$VFOX_TEST_RELEASE_DIR/${url##*/}" .
    elif [[ "$1" == -*f* ]]; then
      exit 22
    else
      printf 'Not Found' >"${url##*/}"
    fi
    ;;
esac
EOF

cat >"$RELEASE_BIN_DIR/uname" <<'EOF'
#!/bin/bash
case "$1" in
  -s) echo "$VFOX_TEST_OS" ;;
  -m) echo "$VFOX_TEST_MACHINE" ;;
esac
EOF

cat >"$RELEASE_BIN_DIR/getconf" <<'EOF'
#!/bin/bash
if [ "${1:-}" = "LONG_BIT" ]; then
  if [ -z "${VFOX_TEST_LONG_BIT:-}" ]; then
    exit 1
  fi
  echo "$VFOX_TEST_LONG_BIT"
  exit 0
fi
exec /usr/bin/getconf "$@"
EOF
chmod +x "$RELEASE_BIN_DIR/curl" "$RELEASE_BIN_DIR/uname" "$RELEASE_BIN_DIR/getconf"

# install_release <uname -s> <uname -m> <$SHELL> [LONG_BIT]: runs the installer in an empty
# directory. Sets INSTALL_STATUS, INSTALL_OUTPUT, INSTALLED, DOWNLOADS and
# LEFT_BEHIND.
install_release() {
  local home="$TMP_ROOT/release-home" work="$TMP_ROOT/release-work" downloads="$TMP_ROOT/release-downloads"
  local long_bit="${4-64}"
  rm -rf "$home" "$work"
  mkdir -p "$home" "$work"
  : >"$downloads"
  INSTALL_STATUS=0
  INSTALL_OUTPUT=$(
    cd "$work"
    HOME="$home" \
      SHELL="$3" \
      PATH="$RELEASE_BIN_DIR:$PATH" \
      GITHUB_TOKEN="" \
      VFOX_TEST_OS="$1" \
      VFOX_TEST_MACHINE="$2" \
      VFOX_TEST_LONG_BIT="$long_bit" \
      VFOX_TEST_RELEASE_DIR="$RELEASE_DIR" \
      VFOX_TEST_DOWNLOADS_FILE="$downloads" \
      bash "$REPO_ROOT/install.sh" --user 2>&1
  ) || INSTALL_STATUS=$?
  INSTALLED=$(cat "$home/.local/bin/vfox" 2>/dev/null || true)
  DOWNLOADS=$(cat "$downloads")
  LEFT_BEHIND=$(ls -A "$work")
}

while read -r os machine want; do
  install_release "$os" "$machine" /bin/bash
  [ "$INSTALL_STATUS" = 0 ] || fail "$os $machine: installer failed: $INSTALL_OUTPUT"
  [ "$DOWNLOADS" = "vfox_9.9.9_$want.tar.gz" ] || fail "$os $machine: downloaded '$DOWNLOADS', want vfox_9.9.9_$want.tar.gz"
  [ "$INSTALLED" = "$want" ] || fail "$os $machine: installed '$INSTALLED', want $want"
  [ -z "$LEFT_BEHIND" ] || fail "$os $machine: left $LEFT_BEHIND behind"
done <<'EOF'
Linux x86_64 linux_x86_64
Linux aarch64 linux_aarch64
Linux arm64 linux_aarch64
Linux armv7l linux_armv7
Linux armv8l linux_armv7
Linux i686 linux_i386
Linux i586 linux_i386
Linux i386 linux_i386
Linux loongarch64 linux_loong64
Darwin arm64 macos_aarch64
Darwin x86_64 macos_x86_64
EOF

# 32-bit ARM userland on a 64-bit Linux kernel reports aarch64/arm64 from uname -m.
for tc in "Linux:aarch64:32:linux_armv7" "Linux:arm64:32:linux_armv7" "Linux:aarch64:64:linux_aarch64" "Linux:aarch64::linux_aarch64" "Darwin:arm64:32:macos_aarch64"; do
  IFS=: read -r os machine long_bit want <<<"$tc"
  install_release "$os" "$machine" /bin/bash "$long_bit"
  [ "$INSTALL_STATUS" = 0 ] || fail "$os $machine LONG_BIT=$long_bit: installer failed: $INSTALL_OUTPUT"
  [ "$DOWNLOADS" = "vfox_9.9.9_$want.tar.gz" ] || fail "$os $machine LONG_BIT=$long_bit: downloaded '$DOWNLOADS', want vfox_9.9.9_$want.tar.gz"
  [ "$INSTALLED" = "$want" ] || fail "$os $machine LONG_BIT=$long_bit: installed '$INSTALLED', want $want"
  [ -z "$LEFT_BEHIND" ] || fail "$os $machine LONG_BIT=$long_bit: left $LEFT_BEHIND behind"
done

while read -r os machine; do
  install_release "$os" "$machine" /bin/bash
  [ "$INSTALL_STATUS" = 1 ] || fail "$os $machine: exit status $INSTALL_STATUS, want 1"
  [[ "$INSTALL_OUTPUT" == *"no prebuilt binary for"*"$machine"* ]] || fail "$os $machine: does not say that there is no binary: $INSTALL_OUTPUT"
  [ -z "$DOWNLOADS" ] || fail "$os $machine: tried to download $DOWNLOADS"
  [ -z "$LEFT_BEHIND" ] || fail "$os $machine: left $LEFT_BEHIND behind"
done <<'EOF'
Linux riscv64
Linux armv6l
Darwin i386
FreeBSD x86_64
EOF

VFOX_TEST_NO_ASSETS=1 install_release Linux x86_64 /bin/bash
[ "$INSTALL_STATUS" = 1 ] || fail "missing asset: exit status $INSTALL_STATUS, want 1"
[[ "$INSTALL_OUTPUT" == *"Failed to download https://github.com/version-fox/vfox/releases/download/v9.9.9/vfox_9.9.9_linux_x86_64.tar.gz"* ]] || fail "missing asset: does not name the URL: $INSTALL_OUTPUT"
[ -z "$LEFT_BEHIND" ] || fail "missing asset: left $LEFT_BEHIND behind"

# The hint is for the login shell, not for the bash that runs the installer.
while read -r shell heading; do
  install_release Linux x86_64 "$shell"
  [[ "$INSTALL_OUTPUT" == *"  For $heading:"* ]] || fail "SHELL=$shell: no hint for $heading: $INSTALL_OUTPUT"
done <<'EOF'
/bin/bash bash
/usr/bin/zsh zsh
/usr/bin/fish fish
/bin/dash bash/zsh
EOF

# Run checksum fixtures independently of the platform fixtures above.
(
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
  -LO | -fLO | http*) cat "$file" >"${url##*/}" ;;
  *) cat "$file" ;;
esac
EOF

  cp "$BIN_DIR/curl" "$BIN_DIR/wget"
  chmod +x "$BIN_DIR/curl" "$BIN_DIR/wget"

  fail() {
    echo "install-test.sh: $*" >&2
    exit 1
  }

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

)
