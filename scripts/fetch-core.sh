#!/usr/bin/env bash
# Builds the patched mihomo core for this machine (or $GOOS/$GOARCH) into
# resources/<os>-<arch>/bin/, where MyGo picks it up as a platform resource.
# The core is built from the pinned source with quic-go's connection ID
# rotation disabled, so Hysteria2 nodes whose servers stall after a connection
# ID change can authenticate. Then the core's notices and the geo data, which
# every platform's app carries.
#
# GOOS=android: the notices and the geo data alone. Android's core is built
# from source and patched (mobile/android/build.sh), not downloaded, and
# its notices say so. GOOS=ios: the same; iOS's core is a library in the
# VPN extension.
set -euo pipefail
OS="${GOOS:-$(go env GOOS)}"
ARCH="${GOARCH:-$(go env GOARCH)}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
if [ "$OS" = android ]; then
  # The version build.sh builds, so the notices name what the app runs.
  VERSION="${MIHOMO_VERSION:-$(sed -n 's/^MIHOMO_VERSION=//p' "$ROOT/mobile/android/build.sh")}"
elif [ "$OS" = ios ]; then
  # The version the VPN extension links (mobile/bridge/tunnel).
  VERSION="${MIHOMO_VERSION:-$(awk '$1 == "github.com/metacubex/mihomo" { print $2 }' "$ROOT/mobile/bridge/go.mod")}"
else
  VERSION="${MIHOMO_VERSION:-v1.19.37-0.20261231103534-341c0ddb0d98}"
fi
# The mihomo module version is a Go pseudo-version for an Alpha commit
# (v1.19.37-0.20261231103534-341c0ddb0d98); the notices and source archive use
# the commit it ends with. A release tag is its own git ref.
case "$VERSION" in
  v*-0.[0-9]*-*) REF="${VERSION##*-}" ;;
  *) REF="$VERSION" ;;
esac
QUIC_VERSION="${QUIC_VERSION:-v0.61.1-0.20261226025636-bf4ee0d6f576}"
QUIC_COMMIT="${QUIC_COMMIT:-${QUIC_VERSION##*-}}"
TAILSCALE_VERSION="${TAILSCALE_VERSION:-v1.106.8}"
DEST="$ROOT/resources/$OS-$ARCH/bin"

# fetch <repo> <tag> <asset> <file>: the release download URL can answer 504
# while GitHub's API serves the same file, so the gh CLI is the fallback.
fetch() {
  echo "fetching $1 $2 $3"
  curl -fL --retry 3 -o "$4" "https://github.com/$1/releases/download/$2/$3" && return
  command -v gh >/dev/null || return 1
  echo "direct download failed; trying the GitHub API"
  gh release download "$2" --repo "$1" --pattern "$3" --output "$4" --clobber
}

# fetch_geo puts the geo data the rules need (GEOSITE / GEOIP) in
# resources/geo, so the first start works offline: the app copies it next
# to the core's config once (App.copyGeo).
fetch_geo() {
  local geo="$ROOT/resources/geo" f src dst
  mkdir -p "$geo"
  for f in "geosite.dat:GeoSite.dat" "geoip-lite.dat:GeoIP.dat"; do
    src="${f%%:*}"; dst="${f##*:}"
    if [ ! -s "$geo/$dst" ]; then
      fetch MetaCubeX/meta-rules-dat latest "$src" "$geo/$dst"
    fi
  done
  ls -la "$geo"
}

# fetch_source <url> <api path> <file>: like fetch, for files outside a release.
fetch_source() {
  curl -fL --retry 3 -o "$3" "$1" && return
  command -v gh >/dev/null || return 1
  echo "direct download failed; trying the GitHub API"
  gh api -H "Accept: application/vnd.github.raw" "$2" > "$3"
}

# notices <how>: the GPL-3.0 notices for the core, which the app carries
# from resources/licenses; how says how bowel comes to run it.
notices() {
NOTICES="$ROOT/resources/licenses/mihomo"
mkdir -p "$NOTICES"
fetch_source "https://raw.githubusercontent.com/MetaCubeX/mihomo/$REF/LICENSE" \
  "repos/MetaCubeX/mihomo/contents/LICENSE?ref=$REF" "$NOTICES/LICENSE"
# The notices below and the app's About section say GPL-3.0, so a future
# version under other terms has to stop the build until they are updated.
if ! grep -q 'GNU GENERAL PUBLIC LICENSE' "$NOTICES/LICENSE" || ! grep -q 'Version 3' "$NOTICES/LICENSE"; then
  echo "mihomo $VERSION is not under GPL-3.0; update the notices in this script" >&2
  exit 1
fi
fetch_source "https://raw.githubusercontent.com/tailscale/tailscale/$TAILSCALE_VERSION/LICENSE" \
  "repos/tailscale/tailscale/contents/LICENSE?ref=$TAILSCALE_VERSION" "$NOTICES/LICENSE.tailscale"
if ! grep -q 'BSD 3-Clause License' "$NOTICES/LICENSE.tailscale" || ! grep -q 'Neither the name of the copyright holder' "$NOTICES/LICENSE.tailscale"; then
  echo "tailscale $TAILSCALE_VERSION is not under BSD-3-Clause; update the notices in this script" >&2
  exit 1
fi
cat > "$NOTICES/SOURCE.txt" <<EOF
mihomo $VERSION
Copyright (C) the mihomo and Clash authors

mihomo is free software under the GNU General Public License, version 3.
See LICENSE in this folder. It comes with ABSOLUTELY NO WARRANTY.

The Tailscale module is built from tailscale $TAILSCALE_VERSION under the
BSD 3-Clause License. See LICENSE.tailscale in this folder. Bowel's hooks
patch is in scripts/patches/tailscale-hooks.patch in bowel's source; the
core's Tailscale status API and state logging patch is in
scripts/patches/mihomo-tailscale.patch.

$1

Source code for this version:
  https://github.com/MetaCubeX/mihomo/tree/$REF
Quic-go source (pinned commit):
  https://github.com/metacubex/quic-go/tree/$QUIC_COMMIT
Tailscale source (pinned version):
  https://github.com/tailscale/tailscale/tree/$TAILSCALE_VERSION
A copy is attached to each bowel release:
  https://github.com/21stware/bowel/releases
EOF
}

# A release attaches the matching source, so it stays available from bowel.
source_copy() {
if [ -n "${MIHOMO_SOURCE_DIR:-}" ]; then
  mkdir -p "$MIHOMO_SOURCE_DIR"
  fetch_source "https://github.com/MetaCubeX/mihomo/archive/$REF.tar.gz" \
    "repos/MetaCubeX/mihomo/tarball/$REF" "$MIHOMO_SOURCE_DIR/mihomo-$VERSION-source.tar.gz"
  fetch_source "https://github.com/metacubex/quic-go/archive/$QUIC_COMMIT.tar.gz" \
    "repos/metacubex/quic-go/tarball/$QUIC_COMMIT" "$MIHOMO_SOURCE_DIR/quic-go-$QUIC_VERSION-$QUIC_COMMIT-source.tar.gz"
  fetch_source "https://github.com/tailscale/tailscale/archive/$TAILSCALE_VERSION.tar.gz" \
    "repos/tailscale/tailscale/tarball/$TAILSCALE_VERSION" "$MIHOMO_SOURCE_DIR/tailscale-$TAILSCALE_VERSION-source.tar.gz"
fi
}

# build_patched_core builds mihomo from the same source as the official
# release, with quic-go's connection ID rotation disabled. Some Hysteria2
# servers stop acknowledging packets after the client switches to a new
# connection ID, leaving the authentication stream stalled; keeping the
# initial connection ID lets those nodes connect.
build_patched_core() {
  local modcache src qsrc work connid buildtime goamd64
  modcache="$(go env GOMODCACHE)"
  src="$modcache/github.com/metacubex/mihomo@$VERSION"
  [ -d "$src" ] || go mod download "github.com/metacubex/mihomo@$VERSION"
  qsrc="$modcache/github.com/metacubex/quic-go@$QUIC_VERSION"
  [ -d "$qsrc" ] || go mod download "github.com/metacubex/quic-go@$QUIC_VERSION"
  work="$(mktemp -d)"
  cp -R "$src/." "$work/mihomo"
  cp -R "$qsrc/." "$work/quic"
  chmod -R u+w "$work"
  "$ROOT/scripts/prepare-tailscale.sh" "$work/tailscale" "$TAILSCALE_VERSION"
  (cd "$work/mihomo" && git apply --whitespace=nowarn "$ROOT/scripts/patches/mihomo-tailscale.patch")
  connid="$work/quic/conn_id_manager.go"
  perl -0pi -e 's/func \(h \*connIDManager\) shouldUpdateConnID\(\) bool \{.*?\n\}\n/func (h *connIDManager) shouldUpdateConnID() bool {\n\treturn false\n}\n/s' "$connid"
  if cmp -s "$qsrc/conn_id_manager.go" "$connid"; then
    echo "connIDManager.shouldUpdateConnID not found in quic-go $QUIC_VERSION" >&2
    rm -rf "$work"
    exit 1
  fi
  (cd "$work/mihomo" && go mod edit \
    -replace="github.com/metacubex/quic-go=$work/quic" \
    -replace="github.com/metacubex/tailscale=$work/tailscale" && go mod tidy)
  buildtime="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  goamd64=""
  [ "$ARCH" = amd64 ] && goamd64="GOAMD64=v1"
  echo "building patched mihomo $VERSION for $OS-$ARCH"
  (cd "$work/mihomo" && env CGO_ENABLED=0 GOOS="$OS" GOARCH="$ARCH" ${goamd64:+"$goamd64"} go build \
    -trimpath -tags with_gvisor \
    -ldflags "-s -w -X github.com/metacubex/mihomo/constant.Version=$VERSION -X github.com/metacubex/mihomo/constant.BuildTime=$buildtime" \
    -o "$DEST/$BIN" .) || { rm -rf "$work"; exit 1; }
  chmod +x "$DEST/$BIN"
  rm -rf "$work"
}

if [ "$OS" = android ]; then
  notices "bowel's Android app runs mihomo as a separate program, built from the
source below with these changes, which mobile/android/build.sh makes:
  - listener/sing_tun/server_android.go: buildAndroidRules does nothing,
    as apps may not read /data/system/packages.list; the VPN service
    leaves apps out instead;
  - tunnel/tunnel.go: with a package-name resolver, the resolver alone
    finds the app behind a connection, as Android 10 and later require;
  - owner_android.go, from mobile/android/owner, is added to its main
    package as that resolver;
  - quic-go's conn_id_manager.go: connIDManager.shouldUpdateConnID returns
    false, keeping the initial QUIC connection ID so Hysteria2 nodes whose
    servers stall after a connection ID change can connect;
  - mihomo's built-in Tailscale outbound adds a /tailscale status API and
    logs backend state changes (scripts/patches/mihomo-tailscale.patch), so
    the app's Tailscale page shows login state and valid devices;
  - the built-in Tailscale module is built from tailscale $TAILSCALE_VERSION
    with bowel's hooks patch (scripts/patches/tailscale-hooks.patch), and is
    renamed to github.com/metacubex/tailscale so mihomo's adapter uses it.
bowel's source code, with build.sh and these files, is attached to each
bowel release."
  source_copy
  fetch_geo
  exit 0
fi
if [ "$OS" = ios ]; then
  notices "bowel's iOS app runs mihomo as a library in its VPN extension
(mobile/bridge/tunnel, mobile/ios/PacketTunnel), built unmodified from the
source below."
  source_copy
  fetch_geo
  exit 0
fi
mkdir -p "$DEST"

if [ "$OS" = windows ]; then
BIN="mihomo.exe"
else
BIN="mihomo"
fi
if [ "$OS" = darwin ]; then
# The name a release build's codesign makes the core's identifier of
# (dev.moho.app.core): macOS 27 shows the core who opens connections only
# under an identifier with a dot. See core.BinName.
BIN="dev.moho.app.core.bin"
rm -f "$DEST/mihomo" # the name before; mygo would bundle it as well
fi
build_patched_core
"$DEST/$BIN" -v 2>/dev/null || true
echo "installed $DEST/$BIN"

notices "bowel builds the mihomo binary from the pinned source as a separate
program, with these changes:
  - quic-go's connIDManager.shouldUpdateConnID returns false, keeping the
    initial QUIC connection ID so Hysteria2 nodes whose servers stall after a
    connection ID change can connect;
  - mihomo's built-in Tailscale outbound adds a /tailscale status API and
    logs backend state changes (scripts/patches/mihomo-tailscale.patch), so
    the built-in Tailscale page shows login state and devices;
  - the built-in Tailscale module is built from tailscale $TAILSCALE_VERSION
    with bowel's hooks patch (scripts/patches/tailscale-hooks.patch), and is
    renamed to github.com/metacubex/tailscale so mihomo's adapter uses it."
source_copy
fetch_geo
