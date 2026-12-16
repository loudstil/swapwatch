#!/bin/sh
# $1 is 1 on install, 2 or more on upgrade. The service is not enabled:
# run "systemctl enable --now swapwatch" to start recording.
systemd-sysusers /usr/lib/sysusers.d/swapwatch.conf >/dev/null 2>&1 || :
systemctl daemon-reload >/dev/null 2>&1 || :
exit 0
