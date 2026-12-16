# swapwatch

A single Go binary that shows how much swap Linux is using, which processes
hold it, and when it peaked. Targets RHEL 8 and 9. Read-only.

Status: **step 0, project setup.** Only `--version` works. The plan is in
[docs/swapwatch blueprint.md](docs/swapwatch%20blueprint.md).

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
make test     # unit tests against testdata/fixtures
make lint     # go vet (+ golangci-lint if installed)
make linux    # static amd64 and arm64 binaries in dist/, with SHA256SUMS
```

Fixtures:

- `make fixtures` regenerates the synthetic snapshots from `scripts/gen-fixtures.sh`.
- `scripts/capture-fixture.sh NAME` captures a real machine's files into
  `NAME.tar.gz`, which you then unpack under `testdata/fixtures/`. The capture
  contains process, user and service names, so review it before committing.
