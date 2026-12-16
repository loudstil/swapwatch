#!/bin/sh
# $1 is 0 when the package is removed, 1 or more on upgrade. On upgrade a
# running recorder restarts on the new binary. History in /var/lib/swapwatch
# is kept either way; delete it by hand if no longer wanted.
systemctl daemon-reload >/dev/null 2>&1 || :
if [ "$1" -ge 1 ]; then
	systemctl try-restart swapwatch.service >/dev/null 2>&1 || :
fi
exit 0
