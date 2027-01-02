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

# verify_signature <version> <checksums.txt URL> <checksums.txt content> lets
# cosign check that the release workflow of vfox signed checksums.txt. It
# follows the rules of `vfox upgrade`, see verifySignature in cmd/commands/upgrade.go.
verify_signature() {
  local version="$1" bundle_url="$2.sigstore.json" checksums="$3"
  local bundle cosign_dir cosign_output

  # The files of a release from v1.0.10 on include the Sigstore bundle
  case "$version" in
    0.* | 1.0.[0-9])
      echo "vfox v$version has no checksums.txt.sigstore.json, so the signature of checksums.txt was not checked."
      return 0
      ;;
  esac

  # A newer release without it is refused even when there is no cosign to read it
  if ! bundle=$($CHECKSUMS_CMD "$bundle_url"); then
    echo "Failed to download ${bundle_url}, which is the signature of checksums.txt."
    return 1
  fi

  if ! command -v cosign &>/dev/null; then
    echo "cosign is not on PATH, so the signature of checksums.txt was not checked."
    return 0
  fi

  if ! cosign_dir=$(mktemp -d); then
    echo "Failed to create a temporary directory to verify the signature of checksums.txt."
    return 1
  fi
  # $(...) removed the newline at the end of checksums.txt, which is signed too
  printf '%s\n' "$checksums" >"$cosign_dir/checksums.txt"
  printf '%s\n' "$bundle" >"$cosign_dir/checksums.txt.sigstore.json"
  if ! cosign_output=$(cosign verify-blob "$cosign_dir/checksums.txt" \
    --bundle "$cosign_dir/checksums.txt.sigstore.json" \
    --certificate-identity-regexp '^https://github[.]com/version-fox/vfox/[.]github/workflows/go-releaser[.]yml@refs/tags/v.+$' \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com 2>&1); then
    rm -rf "$cosign_dir"
    echo "cosign could not verify the signature of checksums.txt:"
    echo "$cosign_output"
    case "$cosign_output" in
      *"bundle does not contain cert"*)
        echo "This cosign is too old to read the signature: use 2.4.2 or later."
        ;;
    esac
    return 1
  fi
  rm -rf "$cosign_dir"
  echo "cosign verified the signature of checksums.txt."
}

main() {
  # Parse command-line arguments
  USER_INSTALL=false
  VERSION=""
  GITHUB_BASE_URL="https://github.com"
  GITHUB_API_URL="https://api.github.com"
  while [ $# -gt 0 ]; do
    case "$1" in
      --user)
        USER_INSTALL=true
        shift
        ;;
      --version)
        if [ -z "$2" ]; then
          echo "Error: --version requires a value (e.g. --version 0.5.6 or --version v0.5.6)"
          exit 1
        fi
        VERSION="$2"
        shift 2
        ;;
      --version=*)
        VERSION="${1#--version=}"
        if [ -z "$VERSION" ]; then
          echo "Error: --version requires a value (e.g. --version=0.5.6)"
          exit 1
        fi
        shift
        ;;
      --vfox-installer-github-base-url=*)
        GITHUB_BASE_URL="${1#--vfox-installer-github-base-url=}"
        GITHUB_BASE_URL="${GITHUB_BASE_URL%/}"
        case "$GITHUB_BASE_URL" in
          https://github.com | http://github.com | */https://github.com | */http://github.com)
            GITHUB_API_URL="${GITHUB_BASE_URL%github.com}api.github.com"
            ;;
          *)
            GITHUB_API_URL="$GITHUB_BASE_URL"
            ;;
        esac
        shift
        ;;
      *)
        echo "Unknown argument: $1"
        echo "Usage: $0 [--user] [--version <version>] [--vfox-installer-github-base-url=<url>]"
        exit 1
        ;;
    esac
  done

  # Strip a leading 'v' from a user-supplied version (we add it back when needed)
  if [ -n "$VERSION" ]; then
    VERSION="${VERSION#v}"
  fi

  # Detect if running in Termux
  IS_TERMUX=false
  case "${HOME:-}" in
    *com.termux*)
      IS_TERMUX=true
      echo "Detected Termux environment"
      ;;
  esac

  # Set installation directory and sudo command based on environment
  if [ "$USER_INSTALL" = true ]; then
    INSTALL_DIR="${HOME}/.local/bin"
    SUDO_CMD=""
    echo "Installing to user directory: $INSTALL_DIR"
  elif [ "$IS_TERMUX" = true ]; then
    INSTALL_DIR="${PREFIX}/bin"
    SUDO_CMD=""
  else
    INSTALL_DIR="/usr/local/bin"
    # Check if sudo is available
    if command -v sudo &>/dev/null; then
      SUDO_CMD="sudo"
    else
      SUDO_CMD=""
    fi
  fi

  # Check if curl or wget is installed
  if command -v curl &>/dev/null; then
    DOWNLOAD_CMD="curl -fLO"
    API_CMD="curl --silent"
    CHECKSUMS_CMD="curl -fsSL"
  elif command -v wget &>/dev/null; then
    DOWNLOAD_CMD="wget"
    API_CMD="wget -qO-"
    CHECKSUMS_CMD="wget -qO-"
  else
    echo "Neither curl nor wget was found. Please install one of them and try again."
    exit 1
  fi

  # Check if sha256sum or shasum is installed
  if command -v sha256sum &>/dev/null; then
    SHA256_CMD="sha256sum"
  elif command -v shasum &>/dev/null; then
    SHA256_CMD="shasum -a 256"
  else
    echo "Neither sha256sum nor shasum was found. One of them is needed to verify the download. Please install one of them and try again."
    exit 1
  fi

  # Get the version: use the user-specified one if provided, otherwise fetch latest
  if [ -n "$VERSION" ]; then
    if [ -n "${GITHUB_TOKEN}" ] && [ "$GITHUB_API_URL" = "https://api.github.com" ]; then
      API_RESPONSE=$($API_CMD --header "Authorization: Bearer ${GITHUB_TOKEN}" "${GITHUB_API_URL}/repos/version-fox/vfox/releases/tags/v${VERSION}")
    else
      API_RESPONSE=$($API_CMD "${GITHUB_API_URL}/repos/version-fox/vfox/releases/tags/v${VERSION}")
    fi
  elif [ -n "${GITHUB_TOKEN}" ] && [ "$GITHUB_API_URL" = "https://api.github.com" ]; then
    API_RESPONSE=$($API_CMD --header "Authorization: Bearer ${GITHUB_TOKEN}" "${GITHUB_API_URL}/repos/version-fox/vfox/releases/latest")
  else
    API_RESPONSE=$($API_CMD "${GITHUB_API_URL}/repos/version-fox/vfox/releases/latest")
  fi

  # Check if the response contains an error message
  if echo "$API_RESPONSE" | grep -q '"message":'; then
    echo "GitHub API Error:"
    echo "$API_RESPONSE"
    exit 1
  fi

  RESOLVED_VERSION=$(echo "$API_RESPONSE" | grep '"tag_name":' | sed -E 's/.*"([^"]+)".*/\1/' | cut -c 2-)
  if [ -z "$RESOLVED_VERSION" ]; then
    if [ -n "$VERSION" ]; then
      echo "Failed to find vfox version v${VERSION} on GitHub. Please verify the version exists at ${GITHUB_BASE_URL}/version-fox/vfox/releases."
    else
      echo "Failed to get the latest version. Please check your network connection and try again."
    fi
    exit 1
  fi
  # A mirror could answer with an older release that is installed without a signature
  if [ -n "$VERSION" ] && [ "$RESOLVED_VERSION" != "$VERSION" ]; then
    echo "Asked for vfox v${VERSION}, but ${GITHUB_API_URL} answered with v${RESOLVED_VERSION}."
    exit 1
  fi
  VERSION="$RESOLVED_VERSION"
  echo "Installing vfox v$VERSION ..."

  # Check if the OS is supported
  OS_TYPE=$(uname -s | tr '[:upper:]' '[:lower:]')
  if [ "$OS_TYPE" = "darwin" ]; then
    OS_TYPE="macos"
  fi

  # Release assets use the names that .goreleaser.yaml gives them
  MACHINE=$(uname -m)
  case "$MACHINE" in
    arm64) ARCH_TYPE="aarch64" ;;
    armv7* | armv8l) ARCH_TYPE="armv7" ;; # armv8l: 32-bit userland on a 64-bit CPU
    i[3-6]86) ARCH_TYPE="i386" ;;
    loongarch64) ARCH_TYPE="loong64" ;;
    *) ARCH_TYPE="$MACHINE" ;;
  esac

  # A 32-bit ARM userland on a 64-bit Linux kernel (e.g. 32-bit Raspberry Pi OS)
  # reports aarch64 from uname -m; install armv7 when getconf reports 32-bit.
  if [ "$OS_TYPE" = "linux" ] && [ "$ARCH_TYPE" = "aarch64" ] && command -v getconf >/dev/null 2>&1; then
    if [ "$(getconf LONG_BIT 2>/dev/null || true)" = "32" ]; then
      ARCH_TYPE="armv7"
    fi
  fi

  case "${OS_TYPE}_${ARCH_TYPE}" in
    linux_aarch64 | linux_armv7 | linux_i386 | linux_loong64 | linux_x86_64) ;;
    macos_aarch64 | macos_x86_64) ;;
    *)
      echo "vfox has no prebuilt binary for ${OS_TYPE} on ${MACHINE}."
      echo "Supported: linux (aarch64, armv7, i386, loong64, x86_64) and macos (aarch64, x86_64)."
      exit 1
      ;;
  esac

  FILENAME="vfox_${VERSION}_${OS_TYPE}_${ARCH_TYPE}"
  TAR_FILE="${FILENAME}.tar.gz"

  # Find the SHA-256 that the release publishes for the archive
  CHECKSUMS_URL="${GITHUB_BASE_URL}/version-fox/vfox/releases/download/v${VERSION}/checksums.txt"
  if ! CHECKSUMS=$($CHECKSUMS_CMD "$CHECKSUMS_URL"); then
    echo "Failed to download ${CHECKSUMS_URL}, which is needed to verify the vfox archive."
    exit 1
  fi
  EXPECTED_SHA256=""
  while read -r SHA256 NAME; do
    # Accept CRLF line endings, the "*" of sha256sum -b and an upper case digest
    NAME="${NAME%$'\r'}"
    if [ "${NAME#\*}" = "$TAR_FILE" ]; then
      EXPECTED_SHA256=$(echo "$SHA256" | tr '[:upper:]' '[:lower:]')
      break
    fi
  done <<<"$CHECKSUMS"
  if [ -z "$EXPECTED_SHA256" ]; then
    echo "No checksum for $TAR_FILE in ${CHECKSUMS_URL}."
    exit 1
  fi
  if ! verify_signature "$VERSION" "$CHECKSUMS_URL" "$CHECKSUMS"; then
    exit 1
  fi

  DOWNLOAD_URL="${GITHUB_BASE_URL}/version-fox/vfox/releases/download/v${VERSION}/${TAR_FILE}"

  echo "$DOWNLOAD_URL"
  if ! $DOWNLOAD_CMD "$DOWNLOAD_URL"; then
    echo "Failed to download $DOWNLOAD_URL"
    exit 1
  fi

  ACTUAL_SHA256=$($SHA256_CMD "$TAR_FILE" | cut -d ' ' -f 1)
  if [ "$ACTUAL_SHA256" != "$EXPECTED_SHA256" ]; then
    echo "$TAR_FILE does not match its checksum in ${CHECKSUMS_URL}."
    echo "Expected SHA-256: $EXPECTED_SHA256"
    echo "Actual SHA-256:   $ACTUAL_SHA256"
    rm -f "$TAR_FILE"
    exit 1
  fi

  if ! tar -zxvf "$TAR_FILE"; then
    echo "Failed to extract vfox binary. Please check if the downloaded file is a valid tar.gz file."
    exit 1
  fi

  # Create installation directory
  if ! $SUDO_CMD mkdir -p "$INSTALL_DIR"; then
    echo "Failed to create $INSTALL_DIR directory. Please check your permissions and try again."
    exit 1
  fi

  if [ ! -d "$INSTALL_DIR" ]; then
    echo "$INSTALL_DIR is not a directory. Please make sure it is a valid directory path."
    exit 1
  fi

  if ! $SUDO_CMD mv "${FILENAME}/vfox" "$INSTALL_DIR"; then
    echo "Failed to move vfox to $INSTALL_DIR. Please check your permissions and try again."
    exit 1
  fi
  rm "$TAR_FILE"
  rm -rf "$FILENAME"
  echo "vfox installed successfully!"

  # Check and update PATH if installing to user directory
  if [ "$USER_INSTALL" = true ]; then
    # Check if ~/.local/bin is in PATH using POSIX-compliant pattern matching
    case ":$PATH:" in
      *":$INSTALL_DIR:"*)
        echo "$INSTALL_DIR is already in your PATH."
        ;;
      *)
        echo ""
        echo "WARNING: $INSTALL_DIR is not in your PATH."
        echo "To add it to your PATH, run one of the following commands based on your shell:"
        echo ""

        # Common export command for bash/zsh. It's printed for the user to run, so
        # $HOME and $PATH stay unexpanded.
        # shellcheck disable=SC2016
        PATH_EXPORT_CMD='export PATH="$HOME/.local/bin:$PATH"'

        # The login shell decides which file is read. The process running this
        # script is always bash, whatever shell started it.
        CURRENT_SHELL=$(basename "${SHELL:-}")

        case "$CURRENT_SHELL" in
          bash)
            echo "  For bash:"
            echo "    echo '$PATH_EXPORT_CMD' >> ~/.bashrc"
            echo "    source ~/.bashrc"
            ;;
          zsh)
            echo "  For zsh:"
            echo "    echo '$PATH_EXPORT_CMD' >> ~/.zshrc"
            echo "    source ~/.zshrc"
            ;;
          fish)
            echo "  For fish:"
            echo "    # Run this in a fish shell:"
            echo "    fish_add_path $INSTALL_DIR"
            echo "    # Or persist it by adding this line to your config:"
            echo "    echo 'fish_add_path $INSTALL_DIR' >> ~/.config/fish/config.fish"
            ;;
          *)
            echo "  For bash/zsh:"
            echo "    echo '$PATH_EXPORT_CMD' >> ~/.bashrc  # or ~/.zshrc"
            echo "    source ~/.bashrc  # or source ~/.zshrc"
            ;;
        esac
        echo ""
        echo "Or manually add $INSTALL_DIR to your PATH in your shell's configuration file."
        ;;
    esac
  fi
}

main "$@"
