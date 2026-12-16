# swapwatch

A single Go binary that shows how much swap Linux is using, which processes
hold it, and when it peaked. Targets RHEL 8 and 9. Read-only.

Status: **step 3, graph and session peaks.** The screen, its graph and
session peak, and `--once` (text or JSON) work. The recorder (24-hour and
7-day history) and settings are not built yet, so history starts when the
screen opens. The plan is in
[docs/swapwatch blueprint.md](docs/swapwatch%20blueprint.md).

## Use

```sh
swapwatch                             # live screen, refreshed every 2 s
swapwatch --once                      # text report, sampled over 2 s
swapwatch --once --group service      # or: process (default), user
swapwatch --once --json               # for scripts; "schema": 1
swapwatch --once --interval 5s        # 100ms to 1m
```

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
| `internal/config` | `config.toml` |
| `internal/ui` | Live screen (Bubble Tea v2, Lip Gloss v2) |
| `internal/units` | Byte and time formatting shared by the screen and `--once` |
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
