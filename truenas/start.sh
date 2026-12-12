#!/usr/bin/env bash
# Installs and starts ugreen-led-daemon on TrueNAS. Run it as root after
# every boot, from a TrueNAS init script (README, Running on TrueNAS). Safe
# to rerun: it writes the settings file, downloads the release binary only
# if it is missing or differs, restarts the daemon, and puts the binary at
# hand in each user's shell.
#   ugreen-led-daemon-truenas-start.sh -d DIR [-u USER]... SETTING=value...
# DIR holds the binary and its settings file, each USER gets the shell
# alias, and each SETTING is one ULD_ line of the settings file.
#
# Each release publishes this script as ugreen-led-daemon-truenas-start.sh,
# with that release's version and binary sha256 written into VERSION and
# BINARY_SHA256 below (truenas/bake.sh). Pinning the script's own sha256
# therefore pins the binary too. -v and -s override them, for tests.
set -euo pipefail

# Set by truenas/bake.sh when a release is built.
readonly VERSION="@VERSION@"
readonly BINARY_SHA256="@BINARY_SHA256@"

readonly REPO_URL="https://github.com/clevi/ugreen-led-daemon"
readonly BINARY_NAME="ugreen-led-daemon"
readonly RELEASE_ASSET="ugreen-led-daemon-linux-amd64"
readonly UNIT="ugreen-led-daemon"
readonly ENV_NAME="ugreen-led-daemon.env"
readonly TAG="ugreen-led-daemon-start"
readonly USAGE="usage: ugreen-led-daemon-truenas-start.sh -d DIR [-u USER]...\
 SETTING=value..."
# Marks the line this script owns in each user's shell startup file.
readonly RC_MARK="# ugreen-led-daemon: added by its TrueNAS start script"

dir=""
version="${VERSION}"
sha256="${BINARY_SHA256}"
users=()
settings=()
# Temp files to remove on exit. A path already moved into place is gone, so
# removing it again does nothing.
tmp_files=()

#######################################
# Removes the temp files this script made.
# Globals:
#   tmp_files
#######################################
cleanup() {
  if (( ${#tmp_files[@]} > 0 )); then
    rm -f -- "${tmp_files[@]}"
  fi
}
trap cleanup EXIT

#######################################
# Makes a temp file next to a path, so moving it there is atomic. The
# caller adds it to tmp_files: this runs in a subshell.
# Arguments:
#   Path the temp file will replace.
# Outputs:
#   Writes the temp file's path to STDOUT.
#######################################
make_tmp() {
  mktemp "$1.XXXXXX"
}

#######################################
# Prints a message and sends it to the system journal.
# Arguments:
#   Message.
# Outputs:
#   Writes the message to STDOUT.
#######################################
say() {
  echo "${TAG}: $*"
  logger -t "${TAG}" -- "$*" 2> /dev/null || true
}

#######################################
# Prints an error, sends it to the system journal, and exits 1.
# Arguments:
#   Message.
# Outputs:
#   Writes the message to STDERR.
#######################################
die() {
  echo "${TAG}: $*" >&2
  logger -p user.err -t "${TAG}" -- "$*" 2> /dev/null || true
  exit 1
}

#######################################
# Reads and checks the arguments.
# Globals:
#   dir, version, sha256, users, settings
# Arguments:
#   The script's arguments.
#######################################
parse_args() {
  local opt user setting
  while getopts ':d:v:s:u:' opt; do
    case "${opt}" in
      d) dir="${OPTARG}" ;;
      v) version="${OPTARG}" ;;
      s) sha256="${OPTARG}" ;;
      u) users+=("${OPTARG}") ;;
      *) die "${USAGE}" ;;
    esac
  done
  shift $((OPTIND - 1))
  settings=("$@")

  # Only these characters, so the path is safe unquoted in the alias line.
  [[ "${dir}" =~ ^/[A-Za-z0-9/_.-]+$ && "${dir}" != *..* ]] \
    || die "-d must be an absolute path of letters, digits and / _ . -," \
      "with no .., got '${dir}'"
  if [[ "${version}" == @* || "${sha256}" == @* ]]; then
    die "this is the script from the repo, which names no release: use the" \
      "one published with a release, or pass -v and -s"
  fi
  [[ "${version}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] \
    || die "-v must be a release tag such as v0.1.0, got '${version}'"
  [[ "${sha256}" =~ ^[0-9a-f]{64}$ ]] \
    || die "-s must be a sha256 (64 lowercase hex characters), got '${sha256}'"
  for user in "${users[@]}"; do
    [[ "${user}" =~ ^[a-z_][a-z0-9_-]*$ ]] || die "bad user name '${user}'"
  done
  (( ${#settings[@]} > 0 )) || die "no settings given"
  for setting in "${settings[@]}"; do
    # Only these characters, so a value can't break the settings file or
    # a shell.
    [[ "${setting}" =~ ^ULD_[A-Z0-9_]+=[A-Za-z0-9#:,._/-]*$ ]] \
      || die "bad setting '${setting}': want ULD_NAME=value"
  done
}

#######################################
# Replaces a file with new contents only if they differ, atomically.
# Arguments:
#   Path of the file.
#   Mode for a new file, such as 644.
# Inputs:
#   The new contents on STDIN.
# Returns:
#   0 if the file changed, 1 if it already had these contents.
#######################################
replace_if_changed() {
  local path="$1" mode="$2" tmp
  tmp="$(make_tmp "${path}")"
  tmp_files+=("${tmp}")
  cat > "${tmp}"
  if [[ -f "${path}" ]] && cmp -s "${tmp}" "${path}"; then
    return 1
  fi
  chmod "${mode}" "${tmp}"
  mv -f "${tmp}" "${path}"
}

#######################################
# Writes the daemon's settings file from the settings arguments.
# Globals:
#   dir, settings
#######################################
write_settings() {
  local env_file="${dir}/${ENV_NAME}"
  if {
    echo "# Written by ugreen-led-daemon-truenas-start.sh at every boot."
    echo "# Change the settings in the init script that runs it, not here."
    printf '%s\n' "${settings[@]}"
  } | replace_if_changed "${env_file}" 644; then
    say "wrote ${env_file}"
  fi
}

#######################################
# Downloads the pinned release into DIR unless the binary there already has
# the pinned sha256.
# Globals:
#   dir, version, sha256
#######################################
install_binary() {
  local binary="${dir}/${BINARY_NAME}" tmp
  local url="${REPO_URL}/releases/download/${version}/${RELEASE_ASSET}"
  if [[ -x "${binary}" ]] \
    && echo "${sha256}  ${binary}" | sha256sum --check --status; then
    return 0
  fi
  say "downloading ${BINARY_NAME} ${version}"
  tmp="$(make_tmp "${binary}")"
  tmp_files+=("${tmp}")
  # Right after boot, DNS or the network may not be up yet, so retry every
  # error, for up to 200 seconds in all: TrueNAS stops this script at 300.
  if ! curl --proto '=https' --tlsv1.2 -fsSL --connect-timeout 15 \
    --max-time 60 --retry 5 --retry-all-errors --retry-max-time 200 \
    -o "${tmp}" "${url}"; then
    die "downloading ${BINARY_NAME} ${version} failed"
  fi
  if ! echo "${sha256}  ${tmp}" | sha256sum --check --status; then
    die "${BINARY_NAME} ${version} doesn't match the pinned sha256;" \
      "not installing it"
  fi
  chmod 755 "${tmp}"
  mv -f "${tmp}" "${binary}"
  say "installed ${binary} ${version}"
}

#######################################
# Stops any running daemon and starts it again as a transient service:
# systemd supervises it until the next boot, when this script runs again.
# Globals:
#   dir
#######################################
start_daemon() {
  # Stopping a unit that isn't loaded fails harmlessly. A transient unit is
  # unloaded once stopped, which frees its name for systemd-run.
  systemctl stop "${UNIT}" 2> /dev/null || true
  systemctl reset-failed "${UNIT}" 2> /dev/null || true
  if ! systemd-run --unit="${UNIT}" \
    --description="Front LEDs (ugreen-led-daemon)" \
    -p Restart=always -p RestartSec=5 -p RestartPreventExitStatus=2 \
    -p EnvironmentFile="${dir}/${ENV_NAME}" \
    "${dir}/${BINARY_NAME}"; then
    die "starting ${UNIT} failed"
  fi
  say "started ${UNIT}"
}

#######################################
# Adds one line to a user's shell startup file so that both
# "ugreen-led-daemon status" and "sudo ugreen-led-daemon status" work. The
# alias for sudo, with its trailing space, makes the shell expand the alias
# after it: sudo resets PATH, so a PATH entry alone wouldn't reach it.
# This runs as root in a folder the user owns, so it never writes through a
# symlink: it builds the new file beside the old one and moves it into place.
# Globals:
#   dir, tmp_files
# Arguments:
#   User name.
#######################################
add_shell_alias() {
  local user="$1" entry home shell rc line tmp
  if ! entry="$(getent passwd "${user}")"; then
    say "no user ${user}; skipping its shell alias"
    return 0
  fi
  IFS=: read -r _ _ _ _ _ home shell <<< "${entry}"
  case "${shell}" in
    */zsh) rc="${home}/.zshrc" ;;
    */bash) rc="${home}/.bashrc" ;;
    *)
      say "${user}'s shell is ${shell}; skipping its shell alias"
      return 0
      ;;
  esac
  if [[ ! -d "${home}" || -L "${home}" ]]; then
    say "${user} has no home folder; skipping its shell alias"
    return 0
  fi
  if [[ -L "${rc}" || ( -e "${rc}" && ! -f "${rc}" ) ]]; then
    say "${rc} isn't a regular file; skipping its shell alias"
    return 0
  fi

  line="alias sudo='sudo ' ${BINARY_NAME}=${dir}/${BINARY_NAME}  ${RC_MARK}"
  if [[ -f "${rc}" ]] && grep -qxF -- "${line}" "${rc}"; then
    return 0
  fi
  tmp="$(make_tmp "${rc}")"
  tmp_files+=("${tmp}")
  if [[ -f "${rc}" ]]; then
    # Keeps the rest of the file and drops an older copy of the line.
    grep -vF -- "${RC_MARK}" "${rc}" > "${tmp}" || true
    chown --reference="${rc}" "${tmp}"
    chmod --reference="${rc}" "${tmp}"
  else
    chown "${user}:" "${tmp}"
    chmod 644 "${tmp}"
  fi
  echo "${line}" >> "${tmp}"
  mv -f "${tmp}" "${rc}"
  say "added the ${BINARY_NAME} alias to ${rc}"
}

main() {
  local user
  parse_args "$@"
  [[ -d "${dir}" ]] || die "${dir} doesn't exist. Is its pool unlocked?"
  write_settings
  install_binary
  start_daemon
  for user in "${users[@]}"; do
    add_shell_alias "${user}"
  done
}

main "$@"
