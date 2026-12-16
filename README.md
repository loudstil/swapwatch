# swapwatch

A single Go binary that shows how much swap Linux is using, which processes
hold it, and when it peaked. Targets RHEL 8 and 9. Read-only.

Status: **step 4, recorder.** The screen, its graph and peaks, `--once`
(text or JSON) and the background recorder work. With the recorder
running, the screen shows 24-hour and 7-day peaks and what held swap at
each. Settings, themes and RPM packages are not built yet. The plan is in
[docs/swapwatch blueprint.md](docs/swapwatch%20blueprint.md).

## Use

```sh
swapwatch                             # live screen, refreshed every 2 s
swapwatch --once                      # text report, sampled over 2 s
swapwatch --once --group service      # or: process (default), user
swapwatch --once --json               # for scripts; "schema": 1
swapwatch --once --interval 5s        # 100ms to 1m
swapwatch record                      # the recorder; normally run by systemd
```

To keep history while nobody is watching, install the recorder as a
service: see [contrib/README.md](contrib/README.md). It samples every 10 s,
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
| `Space` / `q` | Pause / quit |

Processes holding under 1 MB are hidden until the settings screen lets you
change that.

Root is not required. Without it, a `/proc` mounted with `hidepid` shows only
your own processes, and the report says "Partial view".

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
| `contrib` | systemd unit, sysusers file, install notes |
| `testdata/fixtures` | Fake root filesystems: `rhel8`, `rhel9`, `noswap`, `zram`, `hidepid` |

## Develop

Needs Go 1.26 or newer (Bubble Tea v2 requires it). Development works on macOS; the binary runs only on Linux.

```sh
make test     # unit tests and golden files against testdata/fixtures
make lint     # go vet (+ golangci-lint if installed)
make linux    # static amd64 and arm64 binaries in dist/, with SHA256SUMS
```

Fixtures:

- `make fixtures` regenerates the synthetic snapshots from `scripts/gen-fixtures.sh`.
- `scripts/capture-fixture.sh NAME` captures a real machine's files into
  `NAME.tar.gz`, which you then unpack under `testdata/fixtures/`. The capture
  contains process, user and service names, so review it before committing.

After an intended change to the report or the screen, run
`go test ./cmd/swapwatch ./internal/ui -update` and review the diff of the
`testdata/*.golden` files.
