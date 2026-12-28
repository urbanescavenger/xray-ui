#!/bin/sh
# Online updater wrapper for the LuCI app.
#
# The actual update logic lives in the Go binary ("xray-ui update ...") so the
# panel settings page, the CLI and this LuCI wrapper all share one
# implementation. Kept as a small shim because the rpcd/ucode object and older
# installations call /usr/lib/xray-ui/app-update.sh directly.
#
#   app-update.sh check    print current/latest/available as key=value lines
#   app-update.sh update   download and install the latest release, then restart

set -u

PROG=/usr/lib/xray-ui/xray-ui

[ -x "$PROG" ] || {
	echo "xray-ui binary not found: $PROG" >&2
	exit 1
}

case "${1:-}" in
	check)
		exec "$PROG" update check
		;;
	update)
		exec "$PROG" update install
		;;
	*)
		echo "usage: $0 check|update" >&2
		exit 2
		;;
esac
