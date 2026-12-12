#!/usr/bin/env bash
# Offline test of truenas/start.sh and truenas/bake.sh. Puts fake
# systemctl, systemd-run, curl, getent, logger and chown first on PATH, so
# it never touches systemd, the network or real users.
#   truenas/start_test.sh
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
readonly HERE
readonly SCRIPT="${HERE}/start.sh"
readonly BAKE="${HERE}/bake.sh"
TMP="$(mktemp -d)"
readonly TMP
trap 'rm -rf "${TMP}"' EXIT
export TEST_TMP="${TMP}"

# The fake release and its sha256.
readonly RELEASE="fake ugreen-led-daemon binary"
RELEASE_SHA256="$(printf '%s' "${RELEASE}" | sha256sum | cut -d' ' -f1)"
readonly RELEASE_SHA256
readonly VERSION="v0.1.0-rc2"
readonly URL="https://github.com/clevi/ugreen-led-daemon/releases/download/\
v0.1.0-rc2/ugreen-led-daemon-linux-amd64"
readonly MARK="# ugreen-led-daemon: added by its TrueNAS start script"

failures=0

#######################################
# Writes the fakes into ${TMP}/bin.
#######################################
make_fakes() {
  mkdir -p "${TMP}/bin"
  # curl: logs its URL, then writes ${TEST_TMP}/release to its -o file, or
  # fails if ${TEST_TMP}/curl_fails exists.
  cat > "${TMP}/bin/curl" << 'EOF'
#!/usr/bin/env bash
out=""
while (( $# > 0 )); do
  case "$1" in
    -o) out="$2"; shift ;;
    https://*) echo "$1" >> "${TEST_TMP}/curl.log" ;;
  esac
  shift
done
[[ ! -e "${TEST_TMP}/curl_fails" ]] || exit 22
printf '%s' "$(cat "${TEST_TMP}/release")" > "${out}"
EOF
  # systemctl and systemd-run: log their arguments.
  cat > "${TMP}/bin/systemctl" << 'EOF'
#!/usr/bin/env bash
echo "systemctl $*" >> "${TEST_TMP}/systemd.log"
EOF
  cat > "${TMP}/bin/systemd-run" << 'EOF'
#!/usr/bin/env bash
echo "systemd-run $*" >> "${TEST_TMP}/systemd.log"
EOF
  # getent passwd USER: prints USER's line from ${TEST_TMP}/passwd.
  cat > "${TMP}/bin/getent" << 'EOF'
#!/usr/bin/env bash
grep "^$2:" "${TEST_TMP}/passwd"
EOF
  cat > "${TMP}/bin/logger" << 'EOF'
#!/usr/bin/env bash
exit 0
EOF
  cat > "${TMP}/bin/chown" << 'EOF'
#!/usr/bin/env bash
echo "chown $*" >> "${TEST_TMP}/chown.log"
EOF
  chmod +x "${TMP}"/bin/*
}

#######################################
# Starts a test case: an empty tools folder, fresh logs, the fake release,
# and users truenas_admin (zsh), bashuser (bash), daemon (nologin), all with
# empty home folders.
# Globals:
#   DIR
#######################################
reset() {
  rm -rf "${TMP:?}/tools" "${TMP:?}/home" "${TMP:?}"/*.log \
    "${TMP:?}/curl_fails" "${TMP:?}/target"
  DIR="${TMP}/tools"
  mkdir -p "${DIR}" "${TMP}/home/truenas_admin" "${TMP}/home/bashuser"
  printf '%s' "${RELEASE}" > "${TMP}/release"
  : > "${TMP}/systemd.log"
  : > "${TMP}/curl.log"
  cat > "${TMP}/passwd" << EOF
truenas_admin:x:950:950::${TMP}/home/truenas_admin:/usr/bin/zsh
bashuser:x:1001:1001::${TMP}/home/bashuser:/bin/bash
daemon:x:1:1::/usr/sbin:/usr/sbin/nologin
EOF
}

#######################################
# Runs the script with the fakes.
# Arguments:
#   Arguments for start.sh.
# Outputs:
#   The script's output, in ${TMP}/out.
# Returns:
#   The script's exit status.
#######################################
run_script() {
  PATH="${TMP}/bin:${PATH}" "${SCRIPT}" "$@" > "${TMP}/out" 2>&1
}

#######################################
# Runs the script with the usual arguments plus any extra ones.
# Arguments:
#   Extra arguments, placed before the settings.
#######################################
run_default() {
  run_script -d "${DIR}" -v "${VERSION}" -s "${RELEASE_SHA256}" \
    -u truenas_admin "$@" ULD_BAYS=A1,B2,,D4 ULD_NET_IF=enp4s0
}

#######################################
# Records a failure.
# Arguments:
#   Test name.
#   What went wrong.
#######################################
fail() {
  echo "FAIL $1: $2" >&2
  if [[ -f "${TMP}/out" ]]; then
    sed 's/^/  | /' "${TMP}/out" >&2
  fi
  failures=$((failures + 1))
}

#######################################
# Fails unless a file has exactly the given contents.
# Arguments:
#   Test name.
#   Path.
#   Expected contents, without the final newline.
#######################################
expect_file() {
  if [[ ! -f "$2" ]]; then
    fail "$1" "$2 is missing"
  elif [[ "$(cat "$2")" != "$3" ]]; then
    fail "$1" "$2 is '$(cat "$2")', want '$3'"
  fi
}

#######################################
# Fails unless a file has a number of lines.
# Arguments:
#   Test name.
#   Path.
#   Expected line count.
#######################################
expect_lines() {
  local got
  got="$(wc -l < "$2")"
  if (( got != $3 )); then
    fail "$1" "$2 has ${got} lines, want $3: $(cat "$2")"
  fi
}

#######################################
# Fails unless the folder holds exactly the given names.
# Arguments:
#   Test name.
#   Expected names, space-separated and sorted.
#######################################
expect_dir() {
  local got
  got="$(find "${DIR}" -mindepth 1 -maxdepth 1 -printf '%f\n' | sort \
    | tr '\n' ' ' | sed 's/ $//')"
  if [[ "${got}" != "$2" ]]; then
    fail "$1" "tools folder holds '${got}', want '$2'"
  fi
}

test_fresh_install() {
  local t="fresh install"
  reset
  run_default || fail "${t}" "exit status $?"

  expect_file "${t}" "${DIR}/ugreen-led-daemon" "${RELEASE}"
  if [[ ! -x "${DIR}/ugreen-led-daemon" ]]; then
    fail "${t}" "the binary isn't executable"
  fi
  expect_file "${t}" "${DIR}/ugreen-led-daemon.env" "$(cat << 'EOF'
# Written by ugreen-led-daemon-truenas-start.sh at every boot.
# Change the settings in the init script that runs it, not here.
ULD_BAYS=A1,B2,,D4
ULD_NET_IF=enp4s0
EOF
)"
  expect_file "${t}" "${TMP}/curl.log" "${URL}"
  expect_file "${t}" "${TMP}/systemd.log" "$(cat << EOF
systemctl stop ugreen-led-daemon
systemctl reset-failed ugreen-led-daemon
systemd-run --unit=ugreen-led-daemon \
--description=Front LEDs (ugreen-led-daemon) -p Restart=always \
-p RestartSec=5 -p RestartPreventExitStatus=2 \
-p EnvironmentFile=${DIR}/ugreen-led-daemon.env ${DIR}/ugreen-led-daemon
EOF
)"
  expect_file "${t}" "${TMP}/home/truenas_admin/.zshrc" \
    "alias sudo='sudo ' ugreen-led-daemon=${DIR}/ugreen-led-daemon  ${MARK}"
  local new_rc="${TMP}/home/truenas_admin/.zshrc"
  if ! grep -qx "chown truenas_admin: ${new_rc}\..\{6\}" \
    "${TMP}/chown.log"; then
    fail "${t}" "new .zshrc not given to the user: $(cat "${TMP}/chown.log")"
  fi
  if [[ "$(stat -c %a "${TMP}/home/truenas_admin/.zshrc")" != 644 ]]; then
    fail "${t}" "new .zshrc mode isn't 644"
  fi
  if compgen -G "${TMP}/home/truenas_admin/.zshrc.*" > /dev/null; then
    fail "${t}" "left a temp file in the home folder"
  fi
  expect_dir "${t}" "ugreen-led-daemon ugreen-led-daemon.env"
}

test_rerun_changes_nothing_but_restarts() {
  local t="rerun"
  reset
  run_default || fail "${t}" "first run: exit status $?"
  : > "${TMP}/curl.log"
  : > "${TMP}/systemd.log"
  run_default || fail "${t}" "second run: exit status $?"

  expect_lines "${t}" "${TMP}/curl.log" 0
  if grep -q "wrote" "${TMP}/out"; then
    fail "${t}" "rewrote an unchanged settings file"
  fi
  if ! grep -q "^systemd-run " "${TMP}/systemd.log"; then
    fail "${t}" "didn't start the daemon again"
  fi
  expect_lines "${t}" "${TMP}/home/truenas_admin/.zshrc" 1
}

test_new_settings_rewrite_the_file() {
  local t="new settings"
  reset
  run_default || fail "${t}" "first run: exit status $?"
  run_script -d "${DIR}" -v "${VERSION}" -s "${RELEASE_SHA256}" \
    ULD_BAYS=A1 ULD_NET_IF=enp4s0 ULD_NIGHT_START=23:00 \
    || fail "${t}" "second run: exit status $?"

  if ! grep -qxF "ULD_NIGHT_START=23:00" "${DIR}/ugreen-led-daemon.env" \
    || grep -qF "B2" "${DIR}/ugreen-led-daemon.env"; then
    fail "${t}" "settings file is '$(cat "${DIR}/ugreen-led-daemon.env")'"
  fi
}

test_other_version_is_replaced() {
  local t="other version installed"
  reset
  echo "an older release" > "${DIR}/ugreen-led-daemon"
  chmod 755 "${DIR}/ugreen-led-daemon"
  run_default || fail "${t}" "exit status $?"

  expect_file "${t}" "${TMP}/curl.log" "${URL}"
  expect_file "${t}" "${DIR}/ugreen-led-daemon" "${RELEASE}"
}

test_bad_download_is_not_installed() {
  local t="download with the wrong sha256"
  reset
  echo "an older release" > "${DIR}/ugreen-led-daemon"
  printf '%s' "tampered" > "${TMP}/release"
  if run_default; then
    fail "${t}" "exit status 0, want 1"
  fi
  if ! grep -q "doesn't match the pinned sha256" "${TMP}/out"; then
    fail "${t}" "no checksum error"
  fi
  expect_file "${t}" "${DIR}/ugreen-led-daemon" "an older release"
  expect_dir "${t}" "ugreen-led-daemon ugreen-led-daemon.env"
  if grep -q "^systemd-run " "${TMP}/systemd.log"; then
    fail "${t}" "started the daemon anyway"
  fi
}

test_failed_download() {
  local t="failed download"
  reset
  touch "${TMP}/curl_fails"
  if run_default; then
    fail "${t}" "exit status 0, want 1"
  fi
  if ! grep -q "downloading ugreen-led-daemon ${VERSION} failed" \
    "${TMP}/out"; then
    fail "${t}" "no download error"
  fi
  expect_dir "${t}" "ugreen-led-daemon.env"
  if grep -q "^systemd-run " "${TMP}/systemd.log"; then
    fail "${t}" "started the daemon without a binary"
  fi
}

test_missing_dir() {
  local t="missing folder"
  reset
  rmdir "${DIR}"
  if run_default; then
    fail "${t}" "exit status 0, want 1"
  fi
  if ! grep -q "doesn't exist. Is its pool unlocked?" "${TMP}/out"; then
    fail "${t}" "no missing-folder error"
  fi
  expect_lines "${t}" "${TMP}/systemd.log" 0
}

test_bad_arguments() {
  local entry name args
  local -a cases=(
    "relative folder|-d tools -v ${VERSION} -s ${RELEASE_SHA256} ULD_BAYS=A1"
    "folder with ..|-d DIR/.. -v ${VERSION} -s ${RELEASE_SHA256} ULD_BAYS=A1"
    "folder with a ;|-d DIR;reboot -v ${VERSION} -s ${RELEASE_SHA256}\
 ULD_BAYS=A1"
    "bad version|-d DIR -v latest -s ${RELEASE_SHA256} ULD_BAYS=A1"
    "bad sha256|-d DIR -v ${VERSION} -s abc ULD_BAYS=A1"
    "bad user|-d DIR -v ${VERSION} -s ${RELEASE_SHA256} -u Bad;User ULD_BAYS=A1"
    "no settings|-d DIR -v ${VERSION} -s ${RELEASE_SHA256}"
    "not a ULD setting|-d DIR -v ${VERSION} -s ${RELEASE_SHA256} PATH=/tmp"
    "quote in a setting|-d DIR -v ${VERSION} -s ${RELEASE_SHA256} ULD_BAYS=A1'"
    "dollar in a setting|-d DIR -v ${VERSION} -s ${RELEASE_SHA256}\
 ULD_BAYS=\$HOME"
    "unknown flag|-x -d DIR -v ${VERSION} -s ${RELEASE_SHA256} ULD_BAYS=A1"
  )
  for entry in "${cases[@]}"; do
    name="${entry%%|*}"
    reset
    read -r -a args <<< "${entry#*|}"
    args=("${args[@]/#DIR/${DIR}}")
    if run_script "${args[@]}"; then
      fail "bad arguments: ${name}" "exit status 0, want 1"
    fi
    expect_dir "bad arguments: ${name}" ""
    expect_lines "bad arguments: ${name}" "${TMP}/systemd.log" 0
  done

  reset
  if run_script -d "${DIR}" -v "${VERSION}" -s "${RELEASE_SHA256}" \
    "ULD_BAYS=A1 B2"; then
    fail "bad arguments: space in a setting" "exit status 0, want 1"
  fi
}

test_shell_alias_replaces_an_old_line() {
  local t="shell alias update"
  local rc="${TMP}/home/truenas_admin/.zshrc"
  reset
  printf '%s\n' "export EDITOR=vim" \
    "alias sudo='sudo ' ugreen-led-daemon=/old/ugreen-led-daemon  ${MARK}" \
    "alias ll='ls -l'" > "${rc}"
  chmod 600 "${rc}"
  run_default || fail "${t}" "exit status $?"

  expect_file "${t}" "${rc}" "export EDITOR=vim
alias ll='ls -l'
alias sudo='sudo ' ugreen-led-daemon=${DIR}/ugreen-led-daemon  ${MARK}"
  if ! grep -qx "chown --reference=${rc} ${rc}\..\{6\}" "${TMP}/chown.log"; then
    fail "${t}" "didn't keep the owner: $(cat "${TMP}/chown.log")"
  fi
  if [[ "$(stat -c %a "${rc}")" != 600 ]]; then
    fail "${t}" "didn't keep the file's mode 600"
  fi
}

test_shell_alias_skips_a_symlink() {
  local t="symlinked shell file"
  local rc="${TMP}/home/truenas_admin/.zshrc"
  reset
  echo "not yours" > "${TMP}/target"
  ln -s "${TMP}/target" "${rc}"
  run_default || fail "${t}" "exit status $?"

  expect_file "${t}" "${TMP}/target" "not yours"
  if [[ ! -L "${rc}" ]]; then
    fail "${t}" "replaced the symlink"
  fi
  if ! grep -q "isn't a regular file; skipping" "${TMP}/out"; then
    fail "${t}" "didn't say it skipped the symlink"
  fi
}

test_shell_alias_users() {
  local t="shell alias users"
  reset
  run_default -u bashuser -u daemon -u nobody || fail "${t}" "exit status $?"

  expect_file "${t}" "${TMP}/home/bashuser/.bashrc" \
    "alias sudo='sudo ' ugreen-led-daemon=${DIR}/ugreen-led-daemon  ${MARK}"
  if [[ -e "${TMP}/home/bashuser/.zshrc" ]]; then
    fail "${t}" "wrote .zshrc for a bash user"
  fi
  if ! grep -q "daemon's shell is /usr/sbin/nologin; skipping" \
    "${TMP}/out"; then
    fail "${t}" "didn't skip a nologin user"
  fi
  if ! grep -q "no user nobody; skipping" "${TMP}/out"; then
    fail "${t}" "didn't skip a missing user"
  fi
}

test_unbaked_script_needs_a_release() {
  local t="script from the repo"
  reset
  if run_script -d "${DIR}" -u truenas_admin ULD_BAYS=A1; then
    fail "${t}" "exit status 0, want 1"
  fi
  if ! grep -q "this is the script from the repo" "${TMP}/out"; then
    fail "${t}" "no message about the missing release"
  fi
  expect_dir "${t}" ""
}

test_baked_script_installs_its_release() {
  local t="baked script"
  local baked="${TMP}/baked.sh"
  reset
  printf '%s' "${RELEASE}" > "${TMP}/binary"
  "${BAKE}" "${VERSION}" "${TMP}/binary" "${baked}" > "${TMP}/out" 2>&1 \
    || fail "${t}" "bake.sh: exit status $?"
  if grep -q "@VERSION@\|@BINARY_SHA256@" "${baked}"; then
    fail "${t}" "placeholders left in the baked script"
  fi
  if ! grep -qxF "readonly BINARY_SHA256=\"${RELEASE_SHA256}\"" "${baked}"; then
    fail "${t}" "baked script doesn't pin the binary's sha256"
  fi
  if [[ ! -x "${baked}" ]]; then
    fail "${t}" "baked script isn't executable"
  fi

  # No -v or -s: the baked-in release is used.
  PATH="${TMP}/bin:${PATH}" "${baked}" -d "${DIR}" ULD_BAYS=A1 \
    > "${TMP}/out" 2>&1 || fail "${t}" "baked script: exit status $?"
  expect_file "${t}" "${TMP}/curl.log" "${URL}"
  expect_file "${t}" "${DIR}/ugreen-led-daemon" "${RELEASE}"

  # A release whose binary differs from the baked-in sha256 is refused.
  reset
  printf '%s' "tampered" > "${TMP}/release"
  if PATH="${TMP}/bin:${PATH}" "${baked}" -d "${DIR}" ULD_BAYS=A1 \
    > "${TMP}/out" 2>&1; then
    fail "${t}" "installed a binary that doesn't match the baked-in sha256"
  fi
}

test_bake_rejects_bad_input() {
  local t="bake.sh bad input"
  reset
  printf '%s' "${RELEASE}" > "${TMP}/binary"
  if "${BAKE}" latest "${TMP}/binary" "${TMP}/out.sh" > "${TMP}/out" 2>&1; then
    fail "${t}" "accepted the version 'latest'"
  fi
  if "${BAKE}" "${VERSION}" "${TMP}/missing" "${TMP}/out.sh" \
    > "${TMP}/out" 2>&1; then
    fail "${t}" "accepted a missing binary"
  fi
  if "${BAKE}" "${VERSION}" > "${TMP}/out" 2>&1; then
    fail "${t}" "accepted missing arguments"
  fi
}

main() {
  make_fakes
  test_unbaked_script_needs_a_release
  test_baked_script_installs_its_release
  test_bake_rejects_bad_input
  test_fresh_install
  test_rerun_changes_nothing_but_restarts
  test_new_settings_rewrite_the_file
  test_other_version_is_replaced
  test_bad_download_is_not_installed
  test_failed_download
  test_missing_dir
  test_bad_arguments
  test_shell_alias_replaces_an_old_line
  test_shell_alias_skips_a_symlink
  test_shell_alias_users
  if (( failures > 0 )); then
    echo "start_test: ${failures} failure(s)" >&2
    exit 1
  fi
  echo "start_test: all passed"
}

main "$@"
