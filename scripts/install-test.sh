#!/bin/bash
# Copyright 2027 Han Li and contributors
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
  */checksums.txt.sigstore.json) echo '{}' ;;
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

# Keeps a cosign of the machine away from the bundle above.
cat >"$RELEASE_BIN_DIR/cosign" <<'EOF'
#!/bin/bash
exit 0
EOF
chmod +x "$RELEASE_BIN_DIR/curl" "$RELEASE_BIN_DIR/uname" "$RELEASE_BIN_DIR/getconf" "$RELEASE_BIN_DIR/cosign"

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
  echo '{"bundle": 1}' >"$RELEASE_DIR/checksums.txt.sigstore.json"
  echo "new vfox" >"$TMP_ROOT/pack/${TAR_FILE%.tar.gz}/vfox"
  tar -czf "$RELEASE_DIR/$TAR_FILE" -C "$TMP_ROOT/pack" "${TAR_FILE%.tar.gz}"
  SHA256SUM="$(command -v sha256sum)"
  DIGEST="$("$SHA256SUM" "$RELEASE_DIR/$TAR_FILE" | cut -d ' ' -f 1)"
  OTHER_DIGEST="$(printf '%064d' 0)"

  for tool in bash cat cut grep gzip mkdir mktemp mv rm sed tar tr; do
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
  # Records what it is asked to verify, and fails with VFOX_TEST_COSIGN_ERROR.
  cat >"$TMP_ROOT/cosign" <<'EOF'
#!/bin/bash
set -eu
printf '%s\n' "$@" >"$VFOX_TEST_COSIGN_ARGS_FILE"
cat "$2" >"$VFOX_TEST_COSIGN_ARGS_FILE.checksums"
cat "$4" >"$VFOX_TEST_COSIGN_ARGS_FILE.bundle"
if [ -n "${VFOX_TEST_COSIGN_ERROR:-}" ]; then
  echo "$VFOX_TEST_COSIGN_ERROR" >&2
  exit 1
fi
EOF
  chmod +x "$TMP_ROOT/tools/uname" "$TMP_ROOT/shasum" "$TMP_ROOT/cosign"

  # install_release <case> [<tool>...] sets CASE_DIR and returns the installer's status.
  # VFOX_TEST_VERSION is passed on as --version.
  install_release() {
    CASE_DIR="$TMP_ROOT/$1"
    shift
    mkdir -p "$CASE_DIR/work" "$CASE_DIR/tmp"
    cp -R "$TMP_ROOT/tools" "$CASE_DIR/bin"
    ln -s "$@" "$CASE_DIR/bin/"
    (
      cd "$CASE_DIR/work"
      HOME="$CASE_DIR/home" \
        PATH="$CASE_DIR/bin" \
        TMPDIR="$CASE_DIR/tmp" \
        GITHUB_TOKEN="" \
        VFOX_TEST_ARGS_FILE="$CASE_DIR/args" \
        VFOX_TEST_COSIGN_ARGS_FILE="$CASE_DIR/cosign" \
        VFOX_TEST_RELEASE_DIR="$RELEASE_DIR" \
        VFOX_TEST_SHA256SUM="$SHA256SUM" \
        bash "$REPO_ROOT/install.sh" --user ${VFOX_TEST_VERSION:+"--version=$VFOX_TEST_VERSION"} >"$INSTALL_LOG" 2>&1
    )
  }

  expect_installed() {
    install_release "$@" || fail "$1: installer failed: $(cat "$INSTALL_LOG")"
    [ "$(cat "$CASE_DIR/home/.local/bin/vfox")" = "new vfox" ] || fail "$1: vfox was not installed"
    [ -z "$(ls -A "$CASE_DIR/work")$(ls -A "$CASE_DIR/tmp")" ] || fail "$1: installer left files behind"
  }

  expect_refused() {
    if install_release "$@"; then
      fail "$1: installer accepted the archive"
    fi
    [ ! -e "$CASE_DIR/home" ] || fail "$1: installer touched the install directory"
    [ -z "$(ls -A "$CASE_DIR/work")$(ls -A "$CASE_DIR/tmp")" ] || fail "$1: installer left files behind"
  }

  expect_log() {
    grep -Fq "$1" "$INSTALL_LOG" || fail "installer output lacks '$1': $(cat "$INSTALL_LOG")"
  }

  printf '%s  %s\n' "$OTHER_DIGEST" "other.tar.gz" "$DIGEST" "$TAR_FILE" >"$RELEASE_DIR/checksums.txt"
  expect_installed curl-sha256sum "$BIN_DIR/curl" "$SHA256SUM"
  expect_log "cosign is not on PATH, so the signature of checksums.txt was not checked."
  [ "$(grep -c "cosign" "$INSTALL_LOG")" = 1 ] || fail "installer mentions cosign more than once: $(cat "$INSTALL_LOG")"
  expect_installed wget-shasum "$BIN_DIR/wget" "$TMP_ROOT/shasum"

  for downloader in curl wget; do
    expect_installed "signed-$downloader" "$BIN_DIR/$downloader" "$SHA256SUM" "$TMP_ROOT/cosign"
    expect_log "cosign verified the signature of checksums.txt."
    cmp "$RELEASE_DIR/checksums.txt" "$CASE_DIR/cosign.checksums" || fail "cosign got another checksums.txt"
    cmp "$RELEASE_DIR/checksums.txt.sigstore.json" "$CASE_DIR/cosign.bundle" || fail "cosign got another bundle"
    [ "$(sed -e 2d -e 4d "$CASE_DIR/cosign")" = 'verify-blob
--bundle
--certificate-identity-regexp
^https://github[.]com/version-fox/vfox/[.]github/workflows/go-releaser[.]yml@refs/tags/v.+$
--certificate-oidc-issuer
https://token.actions.githubusercontent.com' ] || fail "cosign got other arguments: $(cat "$CASE_DIR/cosign")"
  done

  VFOX_TEST_COSIGN_ERROR="no matching signatures" expect_refused bad-signature "$BIN_DIR/curl" "$SHA256SUM" "$TMP_ROOT/cosign"
  expect_log "cosign could not verify the signature of checksums.txt"
  expect_log "no matching signatures"

  VFOX_TEST_COSIGN_ERROR="bundle does not contain cert for verification" expect_refused old-cosign "$BIN_DIR/curl" "$SHA256SUM" "$TMP_ROOT/cosign"
  expect_log "This cosign is too old to read the signature: use 2.4.2 or later."

  # A signed release without its signature is refused, with and without cosign.
  mv "$RELEASE_DIR/checksums.txt.sigstore.json" "$TMP_ROOT/bundle"
  for downloader in curl wget; do
    expect_refused "missing-signature-$downloader" "$BIN_DIR/$downloader" "$SHA256SUM"
    expect_log "Failed to download https://github.com/version-fox/vfox/releases/download/v9.9.9/checksums.txt.sigstore.json"
    expect_refused "missing-signature-cosign-$downloader" "$BIN_DIR/$downloader" "$SHA256SUM" "$TMP_ROOT/cosign"
    expect_log "Failed to download https://github.com/version-fox/vfox/releases/download/v9.9.9/checksums.txt.sigstore.json"
  done

  # Releases before v1.0.10 have no bundle and are installed without it.
  cp "$RELEASE_DIR/latest" "$RELEASE_DIR/checksums.txt" "$TMP_ROOT/"
  while read -r version want; do
    name="vfox_${version}_linux_x86_64"
    mkdir "$TMP_ROOT/pack/$name"
    cp "$TMP_ROOT/pack/${TAR_FILE%.tar.gz}/vfox" "$TMP_ROOT/pack/$name/"
    tar -czf "$RELEASE_DIR/$name.tar.gz" -C "$TMP_ROOT/pack" "$name"
    printf '{"tag_name": "v%s"}\n' "$version" >"$RELEASE_DIR/latest"
    printf '%s  %s\n' "$("$SHA256SUM" "$RELEASE_DIR/$name.tar.gz" | cut -d ' ' -f 1)" "$name.tar.gz" >"$RELEASE_DIR/checksums.txt"
    "expect_$want" "unsigned-$version" "$BIN_DIR/curl" "$SHA256SUM" "$TMP_ROOT/cosign"
    if [ "$want" = installed ]; then
      expect_log "vfox v$version has no checksums.txt.sigstore.json, so the signature of checksums.txt was not checked."
    fi
    [ ! -e "$CASE_DIR/cosign" ] || fail "unsigned-$version: cosign was run"

    # The same release when --version names it, and when it names another one.
    cp "$RELEASE_DIR/latest" "$RELEASE_DIR/v$version"
    VFOX_TEST_VERSION="v$version" "expect_$want" "named-$version" "$BIN_DIR/curl" "$SHA256SUM"
    mv "$RELEASE_DIR/v$version" "$RELEASE_DIR/v9.9.9"
    VFOX_TEST_VERSION="9.9.9" expect_refused "other-$version" "$BIN_DIR/curl" "$SHA256SUM"
    expect_log "Asked for vfox v9.9.9, but https://api.github.com answered with v$version."
    rm "$RELEASE_DIR/v9.9.9"
  done <<'EOF'
0.5.6 installed
0.10.12 installed
1.0.0 installed
1.0.8 installed
1.0.10 refused
1.0.11 refused
1.1.0 refused
10.0.1 refused
EOF
  mv "$TMP_ROOT/latest" "$TMP_ROOT/checksums.txt" "$RELEASE_DIR/"
  mv "$TMP_ROOT/bundle" "$RELEASE_DIR/checksums.txt.sigstore.json"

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
