#!/bin/sh
# Build the Windows built-in Tailscale edition with the bundled mihomo core.
#
# Usage:
#   scripts/build-tailscale.sh [panel-url] [extra mygo build flags...]
#   scripts/build-tailscale.sh https://panel.example.com
set -eu

panel=${1:-}
if [ $# -gt 0 ]; then
	shift
fi

GOFLAGS="${GOFLAGS:+$GOFLAGS }-tags=builtin_tailscale" \
	./scripts/build-xboard.sh windows/amd64 "$panel" -skip-installer "$@"
