#!/usr/bin/env bash
# Build native Windows x64 app and its non-elevating per-user installer.
set -euo pipefail
. "$(dirname -- "$0")/cloud-env.sh"
cd "$OB_ROOT"; VERSION="${VERSION:-1.0.0-rc.1}"; OUT="${OB_OUT:-$OB_ROOT/dist}"; PKG="${OB_DESKTOP_PACKAGE:-./cmd/offlinebridge}"
case "$VERSION" in *[!0-9A-Za-z.+_-]*|'') echo 'Invalid VERSION' >&2; exit 2;; esac
[[ "$VERSION" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+) ]] || { echo 'Use a semantic VERSION starting with three components' >&2; exit 2; }
VQUAD="${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.${BASH_REMATCH[3]}.0"
command -v go >/dev/null; command -v makensis >/dev/null
mkdir -p "$OUT"; OUT="$(cd "$OUT" && pwd)"; WRK="$(mktemp -d "${TMPDIR:-/tmp}/offlinebridge-windows.XXXXXXXX")"; trap 'rm -rf -- "$WRK"' EXIT
MAIN_DIR="$(GOOS=windows GOARCH=amd64 CGO_ENABLED=0 python3 tools/stage-go-source.py "$PKG" "$WRK/source")"
python3 tools/windows-resource.py "$VERSION" "$WRK" "$WRK/source/$MAIN_DIR"
(cd "$WRK/source" && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid= -H=windowsgui" -o "$WRK/OfflineBridge.exe" "./$MAIN_DIR")
install -m 0644 "$WRK/OfflineBridge.exe" "$OUT/OfflineBridge-$VERSION-windows-x64.exe"
# Include license/notices next to executable. Installer never removes identity, data or selected folders.
test -f LICENSE; cp LICENSE "$WRK/LICENSE.txt"
for f in THIRD_PARTY_NOTICES.txt THIRD_PARTY_NOTICES.md; do if [[ -f "$f" ]]; then cp "$f" "$WRK/NOTICE.txt"; break; fi; done
if [[ ! -e "$WRK/NOTICE.txt" ]]; then echo 'Missing third-party runtime notices; create THIRD_PARTY_NOTICES.txt before release.' >&2; exit 2; fi
makensis -V2 "-DVERSION=$VERSION" "-DVQUAD=$VQUAD" "-DPAYLOAD=$WRK" "-DRESULT=$OUT/OfflineBridge-$VERSION-windows-x64-setup.exe" platform/windows/installer.nsi
test -s "$OUT/OfflineBridge-$VERSION-windows-x64-setup.exe"
echo "Built Windows x64 app and setup in $OUT (Authenticode unsigned unless separately signed)"
