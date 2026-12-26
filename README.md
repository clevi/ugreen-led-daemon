# ugreen-led-daemon

Drives the front-panel LEDs of UGREEN NAS units from disk and network
activity, ZFS health and drive temperature. It runs in userspace with no
kernel module, so it keeps working across TrueNAS updates. Built for TrueNAS.

It targets the DXP4800 GT (hardware validation pending). Other UGREEN models
with the same LED controller (up to 8 bays) should work, but are untested.

## Usage

```sh
# See what every LED shows right now, and why
sudo ugreen-led-daemon status

# Check settings and print what every LED would show without touching hardware
ugreen-led-daemon --config /mnt/hdd/tools/ugreen-led-daemon.env --once --dry-run

# Run as a transient systemd service on TrueNAS (survives updates via init script)
systemd-run --unit=ugreen-led-daemon \
  -p Restart=always -p RestartSec=5 -p RestartPreventExitStatus=2 \
  -p EnvironmentFile=/mnt/hdd/tools/ugreen-led-daemon.env \
  /mnt/hdd/tools/ugreen-led-daemon
```

| Flag | Meaning |
| --- | --- |
| `--config FILE` | Read `KEY=value` settings from a file; environment variables win |
| `--once` | Run one status check, set the LEDs, and exit (no activity) |
| `--dry-run` | Print LED changes to stdout instead of writing to hardware |
| `--version` | Print the version and exit |

See [DESIGN.md](./DESIGN.md) for architecture and deployment details.

### Running on TrueNAS

Each release also publishes `ugreen-led-daemon-truenas-start.sh`, which sets
everything up and is safe to run at every boot. Run as root, it:

1. writes `ugreen-led-daemon.env` from the settings you pass it;
2. downloads the release's binary, unless the one there already matches,
   and installs it only if its sha256 matches the one written into the
   script;
3. restarts the daemon as the transient systemd service `ugreen-led-daemon`;
4. with `-u USER`, adds one alias line to that user's `~/.zshrc` (or
   `~/.bashrc`), so `ugreen-led-daemon status` and
   `sudo ugreen-led-daemon status` work without the full path.

Each release writes its version and its binary's sha256 into the script,
so checking the script's sha256 (listed in `SHA256SUMS`) checks the binary
too.

To set it up, put the script on a dataset, such as `/mnt/hdd/tools`, and add
an Init/Shutdown Script (System > Advanced) of type Command, when Post Init,
that runs it:

```sh
bash /mnt/hdd/tools/ugreen-led-daemon-truenas-start.sh -d /mnt/hdd/tools \
  -u truenas_admin ULD_BAYS=SERIAL1,SERIAL2,,SERIAL4 ULD_NET_IF=enp4s0
```

TrueNAS limits the command to 1024 characters.
[clevi/homelab-infra](https://github.com/clevi/homelab-infra/tree/main/nas)
has a fuller example, managed with OpenTofu: its command also downloads and
checks the script at boot. The script logs to the journal under
`ugreen-led-daemon-start`.

### Checking the LEDs

`ugreen-led-daemon status` checks drive health, temperatures, pools and links
once, then prints what every LED shows and why:

```text
UGREEN LEDs on nas1  18:52:03  ugreen-led-daemon v0.1.0
● Daemon: running (pid 82402)

  ●  power   SCRUB  white breath  hdd ONLINE, scrubbing
  ●  netdev  UP     white solid   enp4s0 up
  ●  disk1   OK     green solid   ZR5A1B2C · sda · ONLINE · 34°C
  ●  disk2   WARM   yellow solid  ZR5A1B2D · sdb · ONLINE · 47°C (warm from 45°C)
  ○  disk3   EMPTY  off           no drive set in ULD_BAYS
  ●  disk4   FAULT  red blink     ZR5A1B2F · not found

✗ Needs attention: disk4 FAULT  (also: power SCRUB, disk2 WARM)
Settings: /mnt/hdd/tools/ugreen-led-daemon.env
```

In a terminal, each dot is drawn in its LED's color and blinks if the LED
does, and each state is colored by its [level](#levels).

- **Safe to run anytime:** it never writes to the LEDs and doesn't need the
  daemon stopped.
- **Run it as root** (`sudo`) so it can read drive temperatures. Without root,
  it says so and shows the temperatures as unknown.
- **Settings:** like the daemon, it reads the environment and
  `--config FILE`. Without `--config`, it reads `ugreen-led-daemon.env` from
  the binary's own folder (following symlinks), so with the binary and its
  env file side by side, `ugreen-led-daemon status` needs no flags.
- **Daemon:** it says whether a daemon holds the lock file, and warns when
  none does, since the LEDs then may not show what it reports.
- **Failed checks:** a check that fails, such as reading a temperature, is
  listed under the table. If no LED needs attention, the summary then says
  the report may be incomplete, not "All OK".
- **No activity:** it shows each LED's state without disk or network
  activity on top. At night it marks dimmed LEDs `(dim)`, and LEDs night
  mode turns off `(night)`.
- **Plain output:** no colors when the output isn't a terminal, when
  `NO_COLOR` is set, when `TERM=dumb`, or with `--no-color`.
- **Exit status:** 0 when it printed the report (whatever the LEDs show), 1
  when interrupted (Ctrl+C) before it could, and 2 for bad arguments or
  settings.

## What the LEDs show

Each LED shows one **state** at a time: the first one in priority order whose
condition is true. Priorities are fixed. Every state has a **level**, used by
[night mode](#night-mode), and a color and effect you can change.

### Bays (`disk1` to `disk8`)

| Priority | State | Condition | Level | Color | Effect |
| --- | --- | --- | --- | --- | --- |
| 1 | `EMPTY` | No drive configured for this bay | none | `off` | `solid` |
| 2 | `FAULT` | Configured drive missing, or its ZFS state isn't `ONLINE` (a hot spare that's `AVAIL` or `INUSE` is fine) | `error` | `red` | `blink` |
| 3 | `HOT` | Temperature at or above `ULD_TEMP_HOT` | `warning` | `orange` | `solid` |
| 4 | `WARM` | Temperature at or above `ULD_TEMP_WARM` | `notice` | `yellow` | `solid` |
| 5 | `UNUSED` | Drive present but in no ZFS pool | `notice` | `blue` | `solid` |
| 6 | `OK` | Drive present and `ONLINE` | `ok` | `green` | `solid` |

### Network (`netdev`)

| Priority | State | Condition | Level | Color | Effect |
| --- | --- | --- | --- | --- | --- |
| 1 | `DOWN` | None of the listed interfaces has a link | `error` | `red` | `blink` |
| 2 | `DEGRADED` | Some, but not all, of the listed interfaces have a link | `warning` | `orange` | `solid` |
| 3 | `UP` | Every listed interface has a link | `ok` | `white` | `solid` |

List only interfaces that should have a link: an unused port in `ULD_NET_IF`
keeps the LED `DEGRADED`. For a bond, list its ports rather than the bond,
which stays up while one of its ports does. `ugreen-led-daemon status` names
the interface that's down.

### Power (`power`)

| Priority | State | Condition | Level | Color | Effect |
| --- | --- | --- | --- | --- | --- |
| 1 | `FAULT` | Any pool, the boot pool included, is `DEGRADED` or worse | `error` | `red` | `blink` |
| 2 | `RESILVER` | A resilver is running | `warning` | `yellow` | `breath` |
| 3 | `SCRUB` | A scrub is running | `notice` | `white` | `breath` |
| 4 | `OK` | Otherwise | `ok` | `white` | `solid` |

### Activity

Disk I/O and network traffic show on top of the current state, but only on
bay `OK`, `WARM`, `HOT` and `UNUSED` and network `DEGRADED` and `UP`. A fault,
an empty bay or a `DOWN` network never shows activity, so activity can't hide a
problem. On `DEGRADED`, activity keeps the state's color whatever
`ULD_NET_ACTIVITY_COLOR` says, so traffic on the remaining links can't hide the
warning.

| Effect | Looks like |
| --- | --- |
| `blink` | A steady blink from the LED controller while there's activity |
| `flicker` | Dark and lit on alternate `ULD_ACTIVITY_MS` ticks while there's I/O, following the real I/O, like a network port light |
| `off` | Activity isn't shown |

### Levels

Levels rank states across all LEDs, like log levels:
`error` > `warning` > `notice` > `ok`. `EMPTY` has no level.

## Configuration

Settings come from environment variables. `--config FILE` also reads `KEY=value`
lines from a file; environment variables override the file. An empty value is
the same as leaving the setting unset. Invalid values and unknown `ULD_`
settings stop the daemon at startup with a message saying what's allowed.

### Hardware

| Variable | Default | Meaning |
| --- | --- | --- |
| `ULD_BAYS` | required | Drive serial numbers in bay order, comma-separated, 1 to 8. An empty entry is an empty bay: `A1B2,C3D4,,E5F6`. |
| `ULD_NET_IF` | required | Network interfaces, comma-separated: `enp4s0,enp9s0` |
| `ULD_CLI` | unset | Optional absolute path to `ugreen_leds_cli`. Unset writes directly over I²C. |

### Temperature

| Variable | Default | Meaning |
| --- | --- | --- |
| `ULD_TEMP_UNIT` | `C` | `C` or `F`. Every temperature setting uses this unit. |
| `ULD_TEMP_WARM` | `45` (°C) or `113` (°F) | `WARM` at or above this |
| `ULD_TEMP_HOT` | `50` (°C) or `122` (°F) | `HOT` at or above this. Must be above `ULD_TEMP_WARM`. |

### Colors and effects

Every state has a `_COLOR` and an `_EFFECT` variable, named
`ULD_<LED>_<STATE>_COLOR` and `ULD_<LED>_<STATE>_EFFECT`, where `<LED>` is
`DISK`, `NET` or `POWER`. Defaults are in the tables above. For example:

```sh
ULD_DISK_FAULT_COLOR=magenta
ULD_DISK_WARM_COLOR=#ff8800
ULD_POWER_SCRUB_EFFECT=solid
```

- **Colors:** `#rrggbb` (the `#` is optional) or one of `off`, `white`, `red`,
  `green`, `blue`, `yellow`, `orange`, `purple`, `cyan`, `magenta`. Names are
  full-strength colors: `orange` is `#ff8000` and `purple` is `#8000ff`.
  `#000000` is the same as `off`.
- **Effects:** `solid`, `blink` or `breath`.

Activity has its own pair per LED group:

| Variable | Default | Meaning |
| --- | --- | --- |
| `ULD_DISK_ACTIVITY_COLOR` | `state` | Color while there's disk I/O. `state` keeps the bay's current color. |
| `ULD_DISK_ACTIVITY_EFFECT` | `blink` | `blink`, `flicker` or `off` |
| `ULD_NET_ACTIVITY_COLOR` | `state` | The same, for network traffic. `DEGRADED` always keeps its own color. |
| `ULD_NET_ACTIVITY_EFFECT` | `blink` | |

### Brightness and timing

All times are whole milliseconds, from 1 to 86400000 (one day). For
`ULD_BLINK_MS` and `ULD_BREATH_MS`, `on + off` must be at most 65535 ms
(the controller's 16-bit timer limit).

| Variable | Default | Meaning |
| --- | --- | --- |
| `ULD_BRIGHTNESS` | `128` | 0 to 255, for every LED |
| `ULD_ACTIVITY_MS` | `125` | How often disk and network counters are read |
| `ULD_STATUS_MS` | `60000` | How often ZFS health and drive temperatures are checked |
| `ULD_BLINK_MS` | `500,500` | On and off times for `blink`, including activity blinking (`on + off <= 65535`) |
| `ULD_BREATH_MS` | `2000,2000` | Fade-in and fade-out times for `breath` (`on + off <= 65535`) |

### Night mode

| Variable | Default | Meaning |
| --- | --- | --- |
| `ULD_NIGHT_START` | unset | Start of night, local 24-hour time (`23:00`). Set both or neither. |
| `ULD_NIGHT_END` | unset | End of night (`07:00`). Night can cross midnight. |
| `ULD_NIGHT_BRIGHTNESS` | `16` | Brightness at night for states below the override level. `0` turns them off. |
| `ULD_NIGHT_OVERRIDE_LEVEL` | `error` | States at this level or above keep `ULD_BRIGHTNESS` at night. `none` dims everything. |

For example, `ULD_NIGHT_BRIGHTNESS=0` with the default override level keeps the
panel dark at night unless a drive fails, every listed link goes down or a pool
degrades. One of several links going down is only a `warning`, so it stays dark
too.

## Credits

The LED controller protocol and the optional `ugreen_leds_cli` tool come from
[miskcoo/ugreen_leds_controller](https://github.com/miskcoo/ugreen_leds_controller)
(MIT). By default this daemon speaks the controller's SMBus block protocol
directly over `/dev/i2c-*` with no external binary.

## License

[MIT](./LICENSE)
