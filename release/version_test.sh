#!/usr/bin/env bash
# Offline test of release/version.sh.
#   release/version_test.sh
set -euo pipefail

VERSION_SH="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/version.sh"
readonly VERSION_SH
TMP="$(mktemp -d)"
readonly TMP
trap 'rm -rf "${TMP}"' EXIT

failures=0

#######################################
# Runs version.sh on a VERSION file with the given contents and checks its
# output.
# Arguments:
#   Test name.
#   File contents, written with printf '%s'.
#   Expected output, or "" to expect a failure.
#######################################
check() {
  local name="$1" contents="$2" want="$3" got
  printf '%s' "${contents}" > "${TMP}/VERSION"
  if got="$("${VERSION_SH}" "${TMP}/VERSION" 2> "${TMP}/err")"; then
    if [[ -z "${want}" ]]; then
      echo "FAIL ${name}: printed '${got}', want a failure" >&2
      failures=$((failures + 1))
    elif [[ "${got}" != "${want}" ]]; then
      echo "FAIL ${name}: printed '${got}', want '${want}'" >&2
      failures=$((failures + 1))
    fi
  elif [[ -n "${want}" ]]; then
    echo "FAIL ${name}: failed ($(cat "${TMP}/err")), want '${want}'" >&2
    failures=$((failures + 1))
  fi
}

main() {
  check "release" $'v1.2.3\n' "v1.2.3"
  check "prerelease" $'v0.1.0-rc4\n' "v0.1.0-rc4"
  check "no final newline" "v0.1.0" "v0.1.0"
  check "dotted prerelease" $'v1.0.0-beta.2\n' "v1.0.0-beta.2"
  check "no v" $'1.2.3\n' ""
  check "two parts" $'v1.2\n' ""
  check "empty" "" ""
  check "trailing space" $'v1.2.3 \n' ""
  check "two lines" $'v1.2.3\nv1.2.4\n' ""
  check "shell characters" $'v1.2.3;reboot\n' ""

  if "${VERSION_SH}" "${TMP}/missing" 2> /dev/null; then
    echo "FAIL missing file: succeeded, want a failure" >&2
    failures=$((failures + 1))
  fi
  local repo_version
  repo_version="$(< "$(dirname "${VERSION_SH}")/../VERSION")"
  if [[ "$("${VERSION_SH}")" != "${repo_version}" ]]; then
    echo "FAIL repo VERSION: doesn't print the repo's VERSION" >&2
    failures=$((failures + 1))
  fi

  if (( failures > 0 )); then
    echo "version_test: ${failures} failure(s)" >&2
    exit 1
  fi
  echo "version_test: all passed"
}

main "$@"
