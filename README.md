[![ci](https://github.com/loudstil/swapwatch/actions/workflows/ci.yml/badge.svg)](https://github.com/loudstil/swapwatch/actions/workflows/ci.yml) [![GitHub go.mod Go version of a Go module](https://img.shields.io/github/go-mod/go-version/gomods/athens.svg)](https://github.com/gomods/athens) [![GitHub tag](https://img.shields.io/github/tag/Naereen/StrapDown.js.svg)](https://github.com/loudstil/swapwatch/tags/)


# swapwatch

A single Go binary that shows how much swap Linux is using, which processes
hold it, and when it peaked. Targets RHEL 8 and 9. Read-only.

## Use

```sh
swapwatch                             # live screen, refreshed every 2 s
swapwatch --once                      # text report, sampled over 2 s
swapwatch --once --group service      # or: process (default), user
swapwatch --once --json               # for scripts; "schema": 1
swapwatch --once --interval 5s        # 100ms to 1m
swapwatch record                      # the recorder; normally run by systemd
```

To keep history while nobody is watching, install the RPM and enable the
recorder: see [contrib/README.md](contrib/README.md). It samples every 10 s,
keeps 7 days (about 70 MB) in `/var/lib/swapwatch/history.db`, and lets
members of the `swapwatch` group read it. The screen reads that file
(`--db` to use another) and shows "recorder on", "recorder off" or
"recorder stopped" in its title bar.

| Key | On the screen |
| --- | --- |
| `↑` `↓` `PgUp` `PgDn` `Home` `End` | Move the selection |
| `Enter` | Details: command, detailed swap from `smaps_rollup`, its own graph; `Esc` goes back |
| `s` | Sort by swap, change over the last minute, or RAM |
| `+` `-` | Zoom the graph: 5 min, 15 min, 1 hour, 6 hours, 24 hours, 7 days |
| `p` | Peaks: open one to see who held swap at that moment |
| `g` | Group by process, service or user |
| `/` | Filter by name, user or PID; `Esc` clears |
| `,` | Settings: theme, refresh, starting sort and group, thresholds |
| `Space` / `q` | Pause / quit |

## Settings

The screen reads `~/.config/swapwatch/config.toml` (or `--config PATH`).
The settings screen (`,`) changes it: changes apply at once and are saved.
Flags such as `--group` and `--interval` win over the file for that run,
and are not saved. `--once` takes only the `[status]` thresholds from it,
so scripts get the same report shape everywhere.

```toml
[screen]
refresh = "2s"          # 100ms to 1m
theme = "dark"          # dark, light or high-contrast
sort = "swap"           # swap, change or ram
group = "process"       # process, service or user
min_swap = "1MB"        # hide smaller processes

[status]
warn_percent = 50       # swap used, %
crit_percent = 80
warn_pressure = 5       # memory pressure, 10 s average, %; CRIT at 3x
```

A misspelt setting or a value out of range stops swapwatch with a message
naming the file and the setting. The themes differ only in colour: status
always comes with a word (OK, WARN, CRIT), and `NO_COLOR` is honoured. The
recorder has its own file, `/etc/swapwatch/config.toml`; see
[contrib/README.md](contrib/README.md).

## Without root

Only installing the RPM and running the recorder as a service need root.

**The screen and `--once`** work for any user. Each process's swap is in
`/proc/PID/status`, which every user can read, so on a normal machine an
ordinary user sees the same totals, rates, pressure and process list as
root. Two things are limited:

- **Details of other users' processes.** The detailed swap on the `Enter`
  screen comes from `smaps_rollup`, which the kernel shows only to the
  process's owner and root. For other users' processes it says
  "needs root"; your own processes show in full.
- **Machines with `hidepid`.** If `/proc` is mounted with `hidepid`, you see
  only your own processes. swapwatch detects this and says "Partial view",
  so the gap is never silent.

**No install needed.** The RPM needs root, but the program is one static
file. Copy `swapwatch-linux-amd64` (or `-arm64`) to, say, `~/bin/swapwatch`,
make it executable and run it. Settings still go to
`~/.config/swapwatch/config.toml`.

**History.** If an admin runs the recorder service, you need only to be in
the `swapwatch` group to read it; without that, the screen works and its
title bar says "history: no access". If nobody runs it, you can run the
recorder yourself, writing to a file you own:

```sh
swapwatch record --db ~/swapwatch/history.db &   # or inside tmux
swapwatch --db ~/swapwatch/history.db            # the screen, reading it
```

It logs that it is not running as root. With `hidepid` it records only your
own processes. Started from a shell with `&`, it can stop when the session
ends (an SSH disconnect, for example); tmux or a systemd user service keeps
it running.

## Layout

| Path | Job |
| --- | --- |
| `cmd/swapwatch` | Commands and flags |
| `internal/procfs` | Reads kernel files under a configurable root |
| `internal/sampler` | Rates, process changes, grouping, likely cause |
| `internal/peak` | In-memory history (peak-preserving) and the session peak |
| `internal/store` | SQLite history (recorder writes, screen reads) |
| `internal/recorder` | `swapwatch record`: sampling, writing, pruning |
| `internal/config` | `config.toml` |
| `internal/ui` | Live screen (Bubble Tea v2, Lip Gloss v2) |
| `internal/units` | Byte and time formatting shared by the screen and `--once` |
| `contrib` | systemd unit, sysusers file, the recorder's `config.toml`, install notes |
| `packaging` | RPM definition (nfpm) and install scripts |
| `testdata/fixtures` | Fake root filesystems: `rhel8`, `rhel9`, `noswap`, `zram`, `hidepid` |

## Develop

Needs Go 1.26 or newer (Bubble Tea v2 requires it). Development works on macOS; the binary runs only on Linux.

```sh
make test     # unit tests and golden files against testdata/fixtures
make lint     # go vet (+ golangci-lint if installed)
make linux    # static amd64 and arm64 binaries in dist/, with SHA256SUMS
make rpm      # RPMs for both, also in dist/
```

Package versions come from a `vX.Y.Z` tag on the commit: tag `v0.1.0` to
build `swapwatch-0.1.0-1`. Untagged builds are `0.1.0~dev.<commit>`, which
RPM sorts below the release. `contrib/config.toml` is generated: after
changing the defaults, run `go test ./internal/config -update`.

Fixtures:

- `make fixtures` regenerates the synthetic snapshots from `scripts/gen-fixtures.sh`.
- `scripts/capture-fixture.sh NAME` captures a real machine's files into
  `NAME.tar.gz`, which you then unpack under `testdata/fixtures/`. The capture
  contains process, user and service names, so review it before committing.

After an intended change to the report or the screen, run
`go test ./cmd/swapwatch ./internal/ui -update` and review the diff of the
`testdata/*.golden` files.
