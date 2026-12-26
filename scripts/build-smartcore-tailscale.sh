#!/bin/sh
# Build the Windows built-in Tailscale edition with Smart Core, the Smart fork
# of mihomo (https://github.com/vernesong/mihomo, Alpha branch).
#
# Point SMARTCORE_BIN at the extracted Smart Core Windows amd64 executable,
# e.g. mihomo-windows-amd64-compatible-alpha-smart-15d3fbb.exe from
# https://github.com/vernesong/mihomo/releases/tag/Prerelease-Alpha:
#
#   SMARTCORE_BIN=/path/to/mihomo-windows-amd64-compatible-alpha-smart-15d3fbb.exe \
#     ./scripts/build-smartcore-tailscale.sh https://app.117741.xyz
#
# The normal mihomo binary and license are put back when the build ends, so
# the regular Windows, Android and macOS builds never carry Smart Core.
set -eu

if [ $# -gt 1 ]; then
	echo "usage: SMARTCORE_BIN=... $0 [panel-url]" >&2
	exit 2
fi
panel=${1:-}
if [ -z "${SMARTCORE_BIN:-}" ]; then
	echo "set SMARTCORE_BIN to the Smart Core Windows amd64 executable (e.g. mihomo-windows-amd64-compatible-alpha-smart-15d3fbb.exe)" >&2
	exit 2
fi
if [ ! -f "$SMARTCORE_BIN" ]; then
	echo "missing $SMARTCORE_BIN" >&2
	exit 2
fi
smart_name=${SMARTCORE_NAME:-alpha-smart-15d3fbb}
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
bin=resources/windows-amd64/bin
licenses=resources/licenses
if [ ! -f "$bin/mihomo.exe" ]; then
	echo "missing $bin/mihomo.exe; run ./scripts/fetch-core.sh first" >&2
	exit 2
fi
backup=$(mktemp -d)
cleanup() {
	if [ -f "$backup/mihomo.exe" ]; then
		rm -f "$bin/mihomo.exe"
		mv -f "$backup/mihomo.exe" "$bin/mihomo.exe"
	fi
	rm -rf "$licenses/smartcore"
	if [ -d "$backup/licenses-mihomo" ]; then
		rm -rf "$licenses/mihomo"
		mv "$backup/licenses-mihomo" "$licenses/mihomo"
	fi
	rm -rf "$backup"
}
trap cleanup EXIT INT TERM
mv "$bin/mihomo.exe" "$backup/mihomo.exe"
cp "$SMARTCORE_BIN" "$bin/mihomo.exe"
chmod +x "$bin/mihomo.exe"
if [ -d "$licenses/mihomo" ]; then
	mv "$licenses/mihomo" "$backup/licenses-mihomo"
fi
mkdir -p "$licenses/smartcore"
if [ -f "$backup/licenses-mihomo/LICENSE" ]; then
	cp "$backup/licenses-mihomo/LICENSE" "$licenses/smartcore/LICENSE"
fi
cat > "$licenses/smartcore/SOURCE.txt" <<EOF
Smart Core ($smart_name), the Smart fork of mihomo
Upstream: https://github.com/vernesong/mihomo (Alpha branch)
Release asset: mihomo-windows-amd64-compatible-$smart_name.zip
License: GPL-3.0 (see LICENSE)

Bundled file:
  bin/mihomo.exe (Smart Core build, GPL-3.0)
EOF
GOFLAGS="${GOFLAGS:+$GOFLAGS }-tags=builtin_tailscale" \
	./scripts/build-xboard.sh windows/amd64 "$panel" -skip-installer
