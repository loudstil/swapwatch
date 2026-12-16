# swapwatch

A single Go binary that shows how much swap Linux is using, which processes
hold it, and when it peaked. Targets RHEL 8 and 9. Read-only.

Status: **step 1, collector.** `--once` works, as text or JSON. The live
screen, graph, recorder and settings are not built yet. The plan is in
[docs/swapwatch blueprint.md](docs/swapwatch%20blueprint.md).

## Use

```sh
swapwatch --once                      # text report, sampled over 2 s
swapwatch --once --group service      # or: process (default), user
swapwatch --once --json               # for scripts; "schema": 1
swapwatch --once --interval 5s        # 100ms to 1m
```

Root is not required. Without it, a `/proc` mounted with `hidepid` shows only
your own processes, and the report says "Partial view".

## Layout

| Path | Job |
| --- | --- |
| `cmd/swapwatch` | Commands and flags |
| `internal/procfs` | Reads kernel files under a configurable root |
| `internal/sampler` | Rates, process changes, grouping, likely cause |
| `internal/peak` | Session, 24-hour and 7-day peaks |
| `internal/store` | SQLite history (recorder writes, screen reads) |
| `internal/config` | `config.toml` |
| `internal/ui` | Terminal screen |
| `testdata/fixtures` | Fake root filesystems: `rhel8`, `rhel9`, `noswap`, `zram`, `hidepid` |

## Develop

Needs Go 1.24 or newer. Development works on macOS; the binary runs only on Linux.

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

After an intended change to the report, run `go test ./cmd/swapwatch -update`
and review the diff of `cmd/swapwatch/testdata/*.golden`.
