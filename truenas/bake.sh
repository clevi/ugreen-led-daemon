#!/usr/bin/env bash
# Writes a release's ugreen-led-daemon-truenas-start.sh: truenas/start.sh
# with the release's version and its binary's sha256 written in, so that
# pinning the script's sha256 also pins the binary. The release workflow
# runs it.
#   truenas/bake.sh VERSION BINARY OUT
set -euo pipefail

#######################################
# Prints an error and exits 1.
# Arguments:
#   Message.
# Outputs:
#   Writes the message to STDERR.
#######################################
die() {
  echo "bake.sh: $*" >&2
  exit 1
}

#######################################
# Fails unless a placeholder is in the script exactly once.
# Arguments:
#   Path of the script.
#   Placeholder, such as @VERSION@.
#######################################
expect_once() {
  local count
  count="$(grep -c -- "$2" "$1" || true)"
  (( count == 1 )) || die "$1 has ${count} lines with $2, want 1"
}

main() {
  (( $# == 3 )) || die "usage: truenas/bake.sh VERSION BINARY OUT"
  local version="$1" binary="$2" out="$3" src sha256
  src="$(dirname "${BASH_SOURCE[0]}")/start.sh"

  [[ "${version}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] \
    || die "VERSION must be a release tag such as v0.1.0, got '${version}'"
  [[ -f "${binary}" ]] || die "no binary at ${binary}"
  expect_once "${src}" "@VERSION@"
  expect_once "${src}" "@BINARY_SHA256@"

  sha256="$(sha256sum "${binary}" | cut -d' ' -f1)"
  sed -e "s/@VERSION@/${version}/" -e "s/@BINARY_SHA256@/${sha256}/" \
    "${src}" > "${out}"
  if grep -q -e "@VERSION@" -e "@BINARY_SHA256@" "${out}"; then
    die "${out} still has a placeholder"
  fi
  chmod 755 "${out}"
  echo "bake.sh: wrote ${out} for ${version}, binary sha256 ${sha256}"
}

main "$@"
