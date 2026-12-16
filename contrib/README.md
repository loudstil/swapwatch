# Installing the recorder

The recorder (`swapwatch record`) runs as a systemd service. It samples
swap every 10 seconds and keeps 7 days of history, about 70 MB, in
`/var/lib/swapwatch/history.db`. The screen reads that file, read-only,
to show 24-hour and 7-day peaks and a graph from before it was opened.

RPM packages that do this for you come in a later step. Until then, as
root:

```sh
install -m 0755 swapwatch-linux-amd64 /usr/bin/swapwatch        # arm64 on ARM
install -m 0644 contrib/swapwatch.sysusers /usr/lib/sysusers.d/swapwatch.conf
systemd-sysusers                                                # creates the swapwatch group
install -m 0644 contrib/swapwatch.service /etc/systemd/system/swapwatch.service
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

Until the settings file arrives, change the recorder with flags in
`ExecStart`, for example `--interval 30s --keep 336h --top 10`, through
`systemctl edit swapwatch`. Then `systemctl restart swapwatch`.

## Removing

```sh
systemctl disable --now swapwatch
rm /etc/systemd/system/swapwatch.service /usr/lib/sysusers.d/swapwatch.conf
rm -r /var/lib/swapwatch        # deletes the history
```
