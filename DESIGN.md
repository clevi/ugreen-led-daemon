# Design

How `ugreen-led-daemon` works. [README.md](./README.md) is the reference for
what each LED shows and every setting; this file explains how the daemon gets
there.

## Goals

- Show disk and network activity, ZFS health and drive temperature on the
  front-panel LEDs of a UGREEN NAS, with no kernel module.
- Keep working across TrueNAS updates without rebuilding anything.
- Make colors, effects, thresholds, timing and night mode configurable, with
  defaults that need no configuration beyond the drives and interfaces.
- Never let a lower-priority state, activity or night mode hide a fault.

Not in v1: configurable priorities, brightness per level, colors per link
speed, reloading settings without a restart, and talking to the LED
controller directly (see [Writing to the LEDs](#writing-to-the-leds)).

## Overview

One long-running process with two timers and one LED writer:

```text
             every ULD_ACTIVITY_MS                every ULD_STATUS_MS
           ┌───────────────────────┐            ┌───────────────────────┐
           │ disk and net counters │            │ zpool status, smartctl│
           └───────────┬───────────┘            └───────────┬───────────┘
                       ▼                                    ▼
                   activity ───────►  compute each LED's look ◄─── status
                                                  │
                                                  ▼
                                      write only what changed
```

- The **activity timer** (default 125 ms) reads cheap kernel counters and
  records, per LED, whether there was I/O since the last tick.
- The **status timer** (default 60 s) runs the slow checks: ZFS state,
  scrubs and resilvers, drive temperatures, and link state. A check never
  overlaps the previous one: if it takes longer than the interval, the next
  one waits.
- After either timer fires, the daemon computes the **look** of every LED
  (color, effect, brightness) and writes only the LEDs whose look changed.

The look is computed by pure functions from the latest inputs and the
settings, with no I/O, so the rules in the README can be tested exhaustively.

## Inputs

| Input | Source | Used for |
| --- | --- | --- |
| Drive per bay | Serial numbers in `ULD_BAYS`, matched to devices (`sda`, …) by `lsblk --json --list --output NAME,PKNAME,TYPE,SERIAL` | Every bay state; a serial with no device is `FAULT` |
| ZFS device state | `zpool status -LP`: the state of the drive's partition in any pool | `FAULT`, `UNUSED`, `OK` |
| Pool state, scrub, resilver | `zpool status -LP`: each pool's state, scan and errors lines | Power `FAULT`, `RESILVER`, `SCRUB` |
| Temperature | `smartctl --nocheck=standby --json --attributes /dev/<disk>`: `temperature.current` | `HOT`, `WARM` |
| Link | `/sys/class/net/<if>/operstate` | Network `DOWN`, `DEGRADED`, `UP` |
| Disk activity | `/proc/diskstats`: reads and writes completed | Bay activity |
| Network activity | `/sys/class/net/<if>/statistics/{rx,tx}_packets` | Network activity |

Details:

- **Drives that are asleep aren't woken.** `--nocheck=standby` makes
  `smartctl` skip a drive in standby or sleep; the bay keeps its last
  temperature. A drive whose temperature can't be read at all is neither
  `WARM` nor `HOT`, and the failure is logged.
- **`smartctl`'s exit status is a bit mask** that is often non-zero for a
  healthy drive (it also flags old errors in the drive's log), so it only
  matters when the output has no temperature.
- **ZFS device states:** a disk takes the worst state of its partitions in
  any pool. `ONLINE`, and `AVAIL` or `INUSE` for a hot spare, are healthy;
  anything else is `FAULT` (an active spare's fault under `spare-N` isn't
  hidden by `INUSE` under `spares`). A drive ZFS has lost may show only by
  GUID ("was /dev/sdb1") or an unresolved path; those aren't matched by
  name, since names can change. When ZFS has an unmatched unhealthy device,
  any configured present drive not in a pool is treated as `FAULT` rather
  than `UNUSED`, so a dying drive whose partition table vanished never shows
  blue. A pool with data errors (`errors:` other than "No known data
  errors") is also unhealthy for the power LED. A scan is running when its
  line says "in progress"; a paused scrub isn't.
- **`lsblk` maps partitions to disks:** each device's `PKNAME` is followed
  up to a `disk`, so `sda1` in `zpool status` belongs to `sda`. Only whole
  disks are matched by serial.
- **Device names can change** between boots, so bays are matched by serial
  on every status check, never cached across checks.
- **Temperatures are compared in the unit of `ULD_TEMP_UNIT`.** `smartctl`
  reports Celsius; the daemon converts before comparing.
- **A failed check keeps the last known state** for that input and logs the
  error, rather than flipping LEDs to a guess. If `zpool` has never succeeded
  yet, power and present bays report `FAULT` rather than guessing `OK` or
  `UNUSED`. A configured drive that disappears is `FAULT` by definition.

## Computing a look

For each LED, in order:

1. **State:** the first state in the README's priority table whose condition
   holds.
2. **Activity:** if the state allows activity (`OK`, `WARM`, `HOT`, `UNUSED`,
   `DEGRADED`, `UP`) and there was I/O this tick, the activity color and effect
   replace the state's. `state` as the activity color keeps the state's color,
   and network `DEGRADED` always keeps it, so traffic can't hide the warning.
3. **Brightness:** `ULD_BRIGHTNESS`, or during night mode
   `ULD_NIGHT_BRIGHTNESS` for states below `ULD_NIGHT_OVERRIDE_LEVEL`.

A look whose color is `off` or whose brightness is 0 is simply "off", the
same however it got there, so switching between two kinds of off never
causes a write.

### Activity effects

- **`blink`:** when activity starts, the LED is set to the controller's
  hardware blink (`ULD_BLINK_MS`), and stays active for a 1-second hold window
  after the last I/O so bursty ZFS or network traffic blinks steadily instead
  of restarting the cycle every tick. The daemon writes only on transitions.
- **`flicker`:** while there's I/O, the LED goes dark and lit on alternate
  activity ticks, starting dark, so even one tick of I/O shows as a short
  dark flash. When the I/O stops it goes back to the state's look. Like a
  network port light, the pattern follows real I/O, at the cost of up to one
  write per LED per tick. With the CLI (below) that's one process start per
  write; native writes make it nearly free. The main loop counts busy ticks
  in a row per LED and the rules pick dark or lit from that count.

## Writing to the LEDs

All writes go through one small interface (set color, effect, brightness on a
named LED), so the transport can change without touching the rules.

**Default: direct I²C.** The daemon loads `i2c-dev` if needed, inspects
`/sys/class/i2c-dev` once at startup, and checks each bus's `I2C_FUNCS` mask
before probing `0x3a` so incapable buses (such as AMD PIIX4 ports that reject
I²C block reads) are never sent unsupported transactions. Once the controller
responds with a valid checksummed status frame, the daemon keeps that single
`/dev/i2c-N` descriptor open and writes 11-byte `smbus-block` frames directly
from Go with zero subprocesses.

**Optional fallback: `ULD_CLI`.** Setting `ULD_CLI` to an absolute path uses an
external [`ugreen_leds_cli`](https://github.com/miskcoo/ugreen_leds_controller)
binary with `UGREEN_LEDS_WRITE_PROTOCOL=smbus-block` instead of direct I²C.

Reference upstream release and CLI flag mapping:

| | |
| --- | --- |
| Release | [`v0.4-beta`](https://github.com/miskcoo/ugreen_leds_controller/releases/tag/v0.4-beta), the first with DXP4800 GT support (experimental) |
| Asset | `ugreen_leds_cli` |
| sha256 | `415ef659b0cf5569184abe7f946dbda90ef7c03db4043fbe84e382127b928723` (checked 2026-12-09) |
| LED names | `power`, `netdev`, `disk1` to `disk8`; bay N is `diskN` |
| Off (color `off` or brightness 0) | `ugreen_leds_cli <led> -off` |
| `solid` | `ugreen_leds_cli <led> -on -color R G B -brightness B` |
| `blink` | the same, plus `-blink T_ON T_OFF` (from `ULD_BLINK_MS`) |
| `breath` | the same, plus `-breath T_ON T_OFF` (from `ULD_BREATH_MS`) |

Brightness must be set on every write: the GT leaves its LEDs at brightness 0
after its startup pattern. At startup the daemon writes every configured LED
once, so the panel matches its state even if something else changed it.

The daemon assumes it owns the LEDs. Don't run the upstream kernel module or
another LED script at the same time.

## Running on TrueNAS

TrueNAS replaces its system files on every update, so a service file
installed in `/etc/systemd` would silently disappear. What survives updates
is TrueNAS's own configuration, including Init/Shutdown Scripts. So the
daemon runs as a **transient systemd service**: a real service, supervised
by systemd, that exists only in memory and is recreated at every boot.

- **Where it lives:** TrueNAS's boot pool can't run programs, so the binary
  and an env file of settings go on a dataset, such as `/mnt/<pool>/tools`.
- **Starting:** a TrueNAS post-init script runs
  `ugreen-led-daemon-truenas-start.sh` (`truenas/start.sh`) at every boot.
  It writes the env file, installs the binary if it's missing or differs,
  and starts it with `systemd-run`:

  ```sh
  systemd-run --unit=ugreen-led-daemon \
    -p Restart=always -p RestartSec=5 -p RestartPreventExitStatus=2 \
    -p EnvironmentFile=/mnt/<pool>/tools/ugreen-led-daemon.env \
    /mnt/<pool>/tools/ugreen-led-daemon
  ```

- **The start script ships with each release.** TrueNAS caps an init
  command at 1024 characters, which is too short for the script itself, so
  the NAS must be able to download it. The release workflow runs
  `truenas/bake.sh`, which writes the release's tag and its binary's sha256
  into the script, and lists the result in `SHA256SUMS`. Pinning the
  script's sha256 therefore pins the binary too: one checksum, not two.
  The script in the repo has placeholders and refuses to run unless given
  `-v` and `-s`, so a copy from `main` can't install something unchecked.
- **Shell access:** with `-u USER`, the script adds
  `alias sudo='sudo ' ugreen-led-daemon=<dir>/ugreen-led-daemon` to the
  user's `~/.zshrc` or `~/.bashrc`. TrueNAS keeps `/usr` read-only and sudo
  resets PATH, so a PATH entry wouldn't reach `sudo ugreen-led-daemon`. It
  runs as root in a folder the user owns, so it builds the new file beside
  the old one and moves it into place, and skips a symlink.
- **Staying up:** systemd restarts it 5 seconds after any crash. A lock file
  (`/run/ugreen-led-daemon.lock`) still guards against a second copy started
  by hand. `--dry-run` skips the lock file so it can run alongside a live
  daemon.
- **After a reboot:** the transient service is gone with the old boot, and
  the post-init script creates it again. The pool holding the binary must be
  unlocked by then, which is automatic for key-encrypted pools; with a
  passphrase, run the script by hand after unlocking.
- **Managing it:** `systemctl status ugreen-led-daemon`,
  `systemctl restart ugreen-led-daemon` (after changing the env file) and
  `journalctl -u ugreen-led-daemon` all work as for any service.
- **Logs:** to stderr, which systemd sends to the journal. The daemon logs
  startup, each LED state change and errors. It never logs activity or
  ticks. An error that repeats (a failing `smartctl`, say) is logged the
  first time, then summarized as "repeated N times" at most every 10 minutes.
  That's a few lines a day in normal use. The journal rotates itself within
  the size limits the OS sets, so there's no log file to clean up.
- **Stopping:** on `SIGTERM` (`systemctl stop`) it exits and leaves the LEDs
  as they are, so a restart doesn't flash them.

Not a TrueNAS App: it needs the host's I²C bus, `/proc`, `/sys`, `zpool` and
`smartctl`, which in a container would mean a privileged container with host
tools mounted in.

How the binary gets onto the NAS and with which settings is up to the
deployment. For Cole's NAS that's
[clevi/homelab-infra](https://github.com/clevi/homelab-infra): it pins a
release by version and sha256, and the init script checks the binary before
running it.

## Validation

Settings are checked once at startup; any failure exits with status 2 and a
message naming the variable and what's allowed. Beyond types and the allowed
values in the README:

- `ULD_BAYS` has 1 to 8 entries, at least one non-empty, with no serial twice.
- `ULD_NET_IF` has at least one interface; interfaces that don't exist are
  an error at startup (a link that later drops shows as `DEGRADED` or
  `DOWN`, not an error).
- `ULD_CLI`, if set, is an absolute path.
- `ULD_TEMP_WARM` is below `ULD_TEMP_HOT`.
- Brightness values are 0 to 255; timings are whole numbers from 1 to
  86400000 ms (one day); temperatures are whole numbers.
- `ULD_NIGHT_START` and `ULD_NIGHT_END` are both set or both unset, in
  `HH:MM` (two digits each), and different. Night uses the system's local
  time zone. The start minute is inside the night; the end minute isn't.
- The config file has one `KEY=value` per line; blank lines and lines
  starting with `#` are ignored; values aren't quoted. Unknown `ULD_` keys,
  in the file or the environment, are errors, so typos don't pass silently.
  So are other keys in the file, and a key set twice in the file. The same
  file works as the systemd `EnvironmentFile`.
- An empty value is the same as unset.
- Every problem is reported at once, one per line, not just the first.

All of this is in `internal/config`, which touches nothing but the
environment and the config file. The one check that needs the host,
whether each `ULD_NET_IF` interface exists, runs at startup in the main
loop's step of the build plan.

## Command line

| Flag | Meaning |
| --- | --- |
| `--config FILE` | Read `KEY=value` settings from a file; environment variables win |
| `--once` | Run one status check, set the LEDs, and exit (no activity) |
| `--dry-run` | Never write to the LEDs. Runs as usual, but prints a line whenever an LED's look would change. With `--once`, prints every LED's look once and exits. |
| `--version` | Print the version and exit |
| `status` | Print what every LED shows and why, then exit (see below) |

`--once --dry-run` is the quickest way to check settings on a new machine.
`--dry-run` on its own lets you watch states and activity change live without
touching the LEDs.

`ugreen-led-daemon status` is for people, not for the service: a one-off
report of every LED's state and the reason for it (README,
[Checking the LEDs](./README.md#checking-the-leds)).

- **Same rules:** it runs the daemon's own status check and state selection,
  then prints instead of writing. It takes no lock and opens no I²C bus, so
  it can run next to a live daemon.
- **Settings:** the environment and `--config FILE`, as for the daemon. With
  no `--config`, it reads `ugreen-led-daemon.env` from the binary's folder
  (symlinks resolved). Only `status` does this: the service gets its settings
  from systemd's `EnvironmentFile`, and nothing it doesn't name.
- **Is the daemon running?** It tries a shared, non-blocking `flock` on the
  lock file and releases it at once. If that fails, a daemon holds the lock,
  and the pid comes from the file. It never creates the lock file. A daemon
  starting in that instant finds the lock taken and exits; systemd restarts
  it. If the check itself fails, such as no permission to read the lock
  file, status says "unknown" and lists the error.
- **Problems it can't check,** such as a failed `smartctl`, are listed under
  the table and don't change the exit status. They do keep the summary from
  saying "All OK", since a failed check can hide a problem. A missing
  `ULD_NET_IF` interface is reported, not fatal, so status still shows
  everything else.
- **Interrupted:** on Ctrl+C the checks are cut short, so status prints no
  report and exits 1.
- **Output:** plain text with ANSI colors only on a terminal. The dot uses
  the LED's own 24-bit color, with ANSI blink for `blink`.
- **No subcommand library:** with one subcommand, `run` dispatches on the
  first argument and `status` has its own `flag.FlagSet`. This keeps the
  module free of dependencies. If more subcommands come, switch to
  [`github.com/google/subcommands`](https://pkg.go.dev/github.com/google/subcommands),
  which Google's Go best practices recommend.

Flag names use hyphens (`--dry-run`) following standard Unix CLI style, as a
deliberate exception to Google's Go best-practices `snake_case` flag rule.

## Code and releases

- **Go,** one static binary (`CGO_ENABLED=0`) for `linux/amd64`, following
  [Google's Go style guide](https://google.github.io/styleguide/go/).
- **Layout:**
  - `cmd/ugreen-led-daemon/`: flags, startup, signal handling, and the
    `status` command.
  - `internal/config/`: settings, defaults and validation.
  - `internal/rules/`: states, priorities, levels and looks (pure functions).
  - `internal/sources/`: lsblk, zpool, smartctl, `/proc` and `/sys` readers.
  - `internal/leds/`: the LED interface, the CLI writer, and a fake for tests.
  - `truenas/`: the TrueNAS start script, `bake.sh` for releases, and their
    offline test (fakes for systemd, curl and users).
  - `release/`: `version.sh`, which reads `VERSION`, and its test.
- **Tests:** table tests for every rule in the README, and parsers tested on
  captured `zpool status`, `smartctl` and `/proc` output in `testdata/`. No
  test touches real hardware.
- **CI:** `gofmt`, `go vet`, `staticcheck`, `go test`, the static build and
  `markdownlint-cli2` on every pull request.
- **Releases:** `VERSION` holds the current release tag, such as
  `v0.1.0-rc5`. To release, change it in a pull request. When that merges,
  the release workflow tags the merge commit, then builds the binary and
  publishes it with the TrueNAS start script and a `SHA256SUMS` file on the
  GitHub release. The tagging is part of the release workflow, because a tag
  pushed by a workflow doesn't start other workflows. A merge that leaves
  `VERSION` at an existing tag releases nothing. A tag pushed by hand still
  works, but must match `VERSION` at its commit. `release/version.sh` reads
  and checks `VERSION`, and CI runs it on every pull request.

## Build plan

Each step is its own pull request, with tests, and leaves `main` working.

1. **Skeleton:** Go module `github.com/clevi/ugreen-led-daemon`, the layout
   above, CI (as above), `--version`.
2. **Vocabulary:** `internal/rules` types that settings are parsed into:
   colors, effects, levels, temperature units, and the state table (priority,
   level, default color and effect). A test checks the table against the
   README's.
3. **Settings:** `internal/config` with every setting, default and rule in
   the README and [Validation](#validation), and `--config`.
4. **Rules:** `internal/rules`: states by priority from inputs, activity on
   top, night brightness. Table tests for every row of the README's state
   tables.
5. **Inputs:** `internal/sources` parsers for `lsblk`, `zpool status -LP`,
   `smartctl -j`, `/proc/diskstats` and `/sys/class/net`, tested on captured
   output in `testdata/`. Partitions (`sda1`) map to their disk (`sda`).
6. **LEDs and main loop:** `internal/leds` (CLI writer with download and
   checksum, plus a fake), the check that each `ULD_NET_IF` interface
   exists, the two timers, write-only-on-change,
   `--once`, `--dry-run`, logging with repeated-error summaries, the lock
   file and `SIGTERM`.
7. **Release:** a workflow that tags a merge changing `VERSION` (or takes a
   tag pushed by hand), builds the static binary and publishes it with the
   TrueNAS start script and `SHA256SUMS`.
8. **Deploy on Cole's NAS:** in
   [clevi/homelab-infra](https://github.com/clevi/homelab-infra), an init
   script that downloads the pinned start script and runs it.

Real hardware is only touched in step 8, by Cole.
