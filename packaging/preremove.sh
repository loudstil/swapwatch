#!/bin/sh
# $1 is 0 when the package is removed, 1 or more on upgrade.
if [ "$1" -eq 0 ]; then
	systemctl --no-reload disable --now swapwatch.service >/dev/null 2>&1 || :
fi
exit 0
