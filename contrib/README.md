# Installing the recorder

The recorder (`swapwatch record`) runs as a systemd service. It samples
swap every 10 seconds and keeps 7 days of history, about 70 MB, in
`/var/lib/swapwatch/history.db`. The screen reads that file, read-only,
to show 24-hour and 7-day peaks and a graph from before it was opened.

## With the RPM (RHEL 8 and 9)

```sh
dnf install ./swapwatch-0.1.0-1.x86_64.rpm     # or .aarch64.rpm on ARM
systemctl enable --now swapwatch               # the package does not start it
```

The package installs `/usr/bin/swapwatch`, the service, the `swapwatch`
group and `/etc/swapwatch/config.toml`. Upgrades keep an edited settings
file and restart a running recorder on the new binary.

## By hand

As root, from a source checkout and a binary from `make linux`:

```sh
install -m 0755 dist/swapwatch-linux-amd64 /usr/bin/swapwatch   # arm64 on ARM
install -m 0644 contrib/swapwatch.sysusers /usr/lib/sysusers.d/swapwatch.conf
systemd-sysusers                                                # creates the swapwatch group
install -m 0644 contrib/swapwatch.service /etc/systemd/system/swapwatch.service
install -D -m 0644 contrib/config.toml /etc/swapwatch/config.toml
systemctl daemon-reload
systemctl enable --now swapwatch
```

Check it:

```sh
systemctl status swapwatch
journalctl -u swapwatch      # "recording every 10s to /var/lib/swapwatch/history.db, keeping 168h0m0s"
```

## Who can read the history

The history holds process names, users and services, never full command
lines. The folder is `0750` and the file `0640`, owned by root and the
`swapwatch` group. To let a user see recorded peaks on the screen:

```sh
usermod -aG swapwatch alice     # takes effect at their next login
```

Without access, the screen still works and says "history: no access".

## Settings

The recorder reads the `[recorder]` section of `/etc/swapwatch/config.toml`
when it starts:

```toml
[recorder]
interval = "10s"        # 1s to 10m
keep_days = 7           # 1 to 90; a week at 10 s is about 70 MB
top_processes = 20      # swap holders stored per sample
```

After a change, run `systemctl restart swapwatch`. A mistake in the file
stops the recorder from starting, and `journalctl -u swapwatch` names it.

On RHEL 8 with cgroup v1 (its default), `MemorySwapMax=0` in the unit has no
effect, so under heavy pressure the recorder itself can be swapped out.
Its samples then arrive late rather than being wrong. Booting with
`systemd.unified_cgroup_hierarchy=1` switches to cgroup v2.

## Removing

```sh
dnf remove swapwatch            # stops and disables the recorder
rm -r /var/lib/swapwatch        # the history is kept until you delete it
```

Installed by hand: `systemctl disable --now swapwatch`, then delete the
files listed above.
