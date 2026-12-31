#!/usr/bin/env bash
# Run on a GUI-capable Mac CI runner with a disposable, unlocked keychain.
set -euo pipefail
if [[ $(uname -s) != Darwin || $# != 1 ]]; then echo 'Usage on macOS: bash platform/macos/smoke.sh <path-to-OfflineBridge.app>' >&2; exit 2; fi
app=$(cd "$1" && pwd -P); here=$(cd "$(dirname "$0")" && pwd -P)
/usr/bin/codesign --verify --deep --strict "$app"
for bin in "$app/Contents/MacOS/OfflineBridge" "$app/Contents/Helpers/offlinebridge-core"; do xcrun lipo "$bin" -verify_arch arm64 x86_64; done
"$app/Contents/MacOS/OfflineBridge" --self-test
python3 "$here/smoke.py" "$app"
