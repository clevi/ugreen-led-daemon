# Design

How `ugreen-led-daemon` works. [README.md](./README.md) is the reference for
what each LED shows and every setting; this file explains how the daemon gets
there. It is a plan: nothing is built yet.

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
| Drive per bay | Serial numbers in `ULD_BAYS`, matched to devices (`sda`, …) by `lsblk` | Every bay state; a serial with no device is `FAULT` |
| ZFS device state | `zpool status -LP`: the state of the drive's partition in any pool | `FAULT`, `UNUSED`, `OK` |
| Pool state, scrub, resilver | `zpool status -LP`: each pool's state and scan line | Power `FAULT`, `RESILVER`, `SCRUB` |
| Temperature | `smartctl -n standby -j -A /dev/<disk>`: `temperature.current` | `HOT`, `WARM` |
| Link | `/sys/class/net/<if>/operstate` | Network `DOWN`, `UP` |
| Disk activity | `/proc/diskstats`: reads and writes completed | Bay activity |
| Network activity | `/sys/class/net/<if>/statistics/{rx,tx}_packets` | Network activity |

Details:

- **Drives that are asleep aren't woken.** `-n standby` makes `smartctl` skip
  a drive in standby; the bay keeps its last temperature. A drive whose
  temperature can't be read at all is neither `WARM` nor `HOT`, and the
  failure is logged.
- **Device names can change** between boots, so bays are matched by serial
  on every status check, never cached across checks.
- **Temperatures are compared in the unit of `ULD_TEMP_UNIT`.** `smartctl`
  reports Celsius; the daemon converts before comparing.
- **A failed check keeps the last known state** for that input and logs the
  error, rather than flipping LEDs to a guess. The exception is a configured
  drive that disappears, which is `FAULT` by definition.

## Computing a look

For each LED, in order:

1. **State:** the first state in the README's priority table whose condition
   holds.
2. **Activity:** if the state allows activity (`OK`, `WARM`, `HOT`, `UNUSED`,
   `UP`) and there was I/O this tick, the activity color and effect replace
   the state's. `state` as the activity color keeps the state's color.
3. **Brightness:** `ULD_BRIGHTNESS`, or during night mode
   `ULD_NIGHT_BRIGHTNESS` for states below `ULD_NIGHT_OVERRIDE_LEVEL`.

### Activity effects

- **`blink`:** when activity starts, the LED is set to the controller's
  hardware blink (`ULD_BLINK_MS`); when it stops, back to the state's look.
  The daemon writes only on those transitions. A busy drive blinks at a
  steady rhythm however much I/O there is.
- **`flicker`:** every activity tick, the LED is on if there was I/O in that
  tick and off if not. The pattern follows real I/O, at the cost of up to one
  write per LED per tick. With the CLI (below) that's one process start per
  write; native writes make it nearly free.

## Writing to the LEDs

All writes go through one small interface (set color, effect, brightness on a
named LED), so the transport can change without touching the rules.

**v1: `ugreen_leds_cli`.** The daemon runs upstream's
[`ugreen_leds_cli`](https://github.com/miskcoo/ugreen_leds_controller), pinned
to a release and checked by sha256. On first run it downloads the pinned
binary next to itself unless `ULD_CLI` points at one. It sets
`UGREEN_LEDS_WRITE_PROTOCOL=smbus-block`, which the DXP4800 GT needs, and
loads `i2c-dev` if it isn't loaded.

**Later: direct I²C.** The controller is at address `0x3a` on the SMBus
adapter, and each LED is set by a 12-byte write with a checksum (documented
upstream). Writing that from Go with the device kept open removes the
per-write process start, which is what makes `flicker` cheap. It would sit
behind the same interface and be selected by a setting.

The daemon assumes it owns the LEDs. Don't run the upstream kernel module or
another LED script at the same time.

## Running on TrueNAS

- **Where it lives:** TrueNAS's boot pool can't run programs, so the binary
  (and the downloaded CLI) go on a dataset, such as `/mnt/<pool>/tools`.
- **Starting:** a TrueNAS post-init script starts it in the background with
  its settings as environment variables.
- **Staying up:** a cron job every few minutes starts it again if it isn't
  running. A lock file (`/run/ugreen-led-daemon.lock`) keeps it to one
  instance, so the cron job can't start a second.
- **Logs:** to stderr, one line per state change or error, never per tick.
  The start command pipes them to syslog (`logger -t ugreen-led-daemon`).
- **Stopping:** on `SIGTERM` it exits and leaves the LEDs as they are, so a
  restart doesn't flash them.

How the binary gets onto the NAS and with which settings is up to the
deployment. For Cole's NAS that's
[clevi/homelab-infra](https://github.com/clevi/homelab-infra): it pins a
release by version and sha256, and the init script checks the binary before
running it.

## Command line

| Flag | Meaning |
| --- | --- |
| `--config FILE` | Read `KEY=value` settings from a file; environment variables win |
| `--once` | Run one status check, set the LEDs, and exit (no activity) |
| `--dry-run` | Never write to the LEDs. Runs as usual, but prints a line whenever an LED's look would change. With `--once`, prints every LED's look once and exits. |
| `--version` | Print the version and exit |

`--once --dry-run` is the quickest way to check settings on a new machine.
`--dry-run` on its own lets you watch states and activity change live without
touching the LEDs.

## Code and releases

- **Go,** one static binary (`CGO_ENABLED=0`) for `linux/amd64`, following
  [Google's Go style guide](https://google.github.io/styleguide/go/).
- **Layout:**
  - `cmd/ugreen-led-daemon/`: flags, startup, signal handling.
  - `internal/config/`: settings, defaults and validation.
  - `internal/rules/`: states, priorities, levels and looks (pure functions).
  - `internal/sources/`: lsblk, zpool, smartctl, `/proc` and `/sys` readers.
  - `internal/leds/`: the LED interface, the CLI writer, and a fake for tests.
- **Tests:** table tests for every rule in the README, and parsers tested on
  captured `zpool status`, `smartctl` and `/proc` output in `testdata/`. No
  test touches real hardware.
- **CI:** `gofmt`, `go vet`, `staticcheck` and `go test` on every pull request.
- **Releases:** tagging `vX.Y.Z` builds the binary and publishes it with a
  `SHA256SUMS` file on the GitHub release.
