#!/bin/sh
# Build a platform with an optional default Xboard panel address.
#
# Usage:
#   scripts/build-xboard.sh <platform> [panel-url] [extra mygo build flags...]
#   scripts/build-xboard.sh windows/amd64 https://panel.example.com
#   scripts/build-xboard.sh android/arm64
#   scripts/build-xboard.sh darwin/arm64 https://panel.example.com -skip-notarize -sign -
#
# With a panel address, the first-run login form is pre-filled with it (the
# user can still change it). Without one, the form starts empty.
set -eu

if [ $# -lt 1 ]; then
	echo "usage: $0 <platform> [panel-url] [mygo build flags...]" >&2
	exit 2
fi

platform=$1
shift
panel=""
if [ $# -gt 0 ]; then
	case "$1" in
	http://* | https://*) panel=$1; shift ;;
	"") shift ;;
	esac
fi

if [ -n "$panel" ]; then
	export MYGO_LDFLAGS="${MYGO_LDFLAGS:-} -X main.xboardDefaultPanel=$panel"
fi

exec go tool mygo build -platform "$platform" "$@" .
