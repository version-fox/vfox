#!/bin/bash
# ci-download.sh - Download a pinned release asset in CI, verifying its SHA-256.
# Usage: scripts/ci-download.sh <url> <output> <sha256>
#
# GitHub answers HTTP 618 when the signed redirect to
# release-assets.githubusercontent.com has already expired, and asking for the
# same URL again returns the same stale redirect for minutes, so curl --retry
# cannot recover from it. A URL that has not been requested before gets a fresh
# redirect, so every attempt here carries its own query string. See
# https://github.com/version-fox/vfox/issues/876.
set -eu

url="$1"
output="$2"
sha256="$3"
attempts="${CI_DOWNLOAD_ATTEMPTS:-4}"
delay="${CI_DOWNLOAD_DELAY:-5}"

for ((attempt = 1; attempt <= attempts; attempt++)); do
  nonce="${GITHUB_RUN_ID:-local}-${GITHUB_RUN_ATTEMPT:-0}-$$-${attempt}"
  if curl --fail --silent --show-error --location \
    --output "${output}" "${url}?ci-attempt=${nonce}" &&
    echo "${sha256}  ${output}" | sha256sum --check --strict -; then
    exit 0
  fi
  rm -f "${output}"
  if ((attempt < attempts)); then
    echo "Attempt ${attempt} of ${attempts} failed for ${url}; retrying in ${delay}s" >&2
    sleep "${delay}"
  fi
done

echo "Giving up on ${url} after ${attempts} attempts" >&2
exit 1
