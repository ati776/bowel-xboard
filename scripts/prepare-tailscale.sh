#!/usr/bin/env bash
# Materializes the pinned upstream Tailscale source, applies bowel's hooks
# patch, and renames the Go module to github.com/metacubex/tailscale so it can
# replace the Tailscale module that mihomo imports.
#
# Usage: scripts/prepare-tailscale.sh <dest-dir> [version]
set -euo pipefail
if [ $# -lt 1 ] || [ $# -gt 2 ]; then
  echo "usage: $0 <dest-dir> [version]" >&2
  exit 2
fi
DEST="$1"
VERSION="${2:-${TAILSCALE_VERSION:-v1.106.8}}"
case "$VERSION" in
  v*) ;;
  *) VERSION="v$VERSION" ;;
esac
[ -n "$DEST" ] && [ "$DEST" != / ] || {
  echo "refusing to use $DEST as the destination" >&2
  exit 1
}
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PATCH="$ROOT/scripts/patches/tailscale-hooks.patch"
[ -f "$PATCH" ] || { echo "missing $PATCH" >&2; exit 1; }

MODCACHE="$(go env GOMODCACHE)"
SRC="${MODCACHE%/}/tailscale.com@$VERSION"
if [ ! -d "$SRC" ]; then
  go mod download "tailscale.com@$VERSION"
fi
[ -d "$SRC" ] || { echo "tailscale $VERSION not found in the module cache" >&2; exit 1; }

rm -rf "$DEST"
mkdir -p "$DEST"
cp -R "$SRC/." "$DEST/"
chmod -R u+w "$DEST"

(cd "$DEST" && git apply --whitespace=nowarn "$PATCH")
perl -pi -e 's|^module tailscale\.com$|module github.com/metacubex/tailscale|' "$DEST/go.mod"

list="$(mktemp)"
trap 'rm -f "$list"' EXIT
find "$DEST" -type f -name '*.go' -exec grep -lZ '"tailscale\.com/' {} + >"$list" || true
if [ -s "$list" ]; then
  xargs -0 perl -pi -e 's|"tailscale\.com/|"github.com/metacubex/tailscale/|g' <"$list"
fi
