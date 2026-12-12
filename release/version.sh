#!/usr/bin/env bash
# Prints the release tag from the repo's VERSION file, such as v0.1.0 or
# v0.1.0-rc4, after checking it's a valid tag. CI runs it on every pull
# request; the release workflow runs it to tag a merge that changes VERSION.
#   release/version.sh [VERSION_FILE]
set -euo pipefail

#######################################
# Prints an error and exits 1.
# Arguments:
#   Message.
# Outputs:
#   Writes the message to STDERR.
#######################################
die() {
  echo "version.sh: $*" >&2
  exit 1
}

main() {
  local file="${1:-$(dirname "${BASH_SOURCE[0]}")/../VERSION}" version lines
  [[ -f "${file}" ]] || die "no VERSION file at ${file}"
  lines="$(wc -l < "${file}")"
  (( lines <= 1 )) || die "${file} has ${lines} lines, want one"
  version="$(< "${file}")"
  [[ "${version}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] \
    || die "${file} holds '${version}', want a tag such as v0.1.0 or" \
      "v0.1.0-rc4"
  echo "${version}"
}

main "$@"
