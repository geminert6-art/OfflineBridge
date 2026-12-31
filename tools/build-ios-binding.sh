#!/usr/bin/env bash
# Build the pinned static XCFramework for Xcode without modifying the user's
# global tool installation. Use the default destination to open platform/ios.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
if [[ "$(uname -s)" != Darwin ]]; then
  echo 'Building the iOS framework requires macOS with Xcode (not just the command-line tools).' >&2; exit 2
fi
[[ $# -le 1 ]] || { echo 'Usage: bash tools/build-ios-binding.sh [new-framework-path/Mobile.xcframework]' >&2; exit 2; }
OUT="${1:-$ROOT/artifacts/Apple/Mobile.xcframework}"
[[ "$(basename "$OUT")" == Mobile.xcframework ]] || { echo 'Use framework name Mobile.xcframework.' >&2; exit 2; }
[[ ! -e "$OUT" && ! -L "$OUT" ]] || { echo 'Destination exists. Move the old build aside or choose a new destination.' >&2; exit 2; }
mkdir -p "$(dirname "$OUT")"
OUT="$(cd "$(dirname "$OUT")" && pwd -P)/Mobile.xcframework"
cd "$ROOT"
export GOWORK=off GOTOOLCHAIN=local
[[ "$(go env GOVERSION)" == go1.27.5 ]] || { echo 'Expected Go 1.27.5 (see tools/APPLE_BUILD.md).' >&2; exit 2; }
xcrun --sdk iphoneos --show-sdk-version >/dev/null
xcrun --sdk iphonesimulator --show-sdk-version >/dev/null
# The pinned gomobile bind implementation installs no tool at runtime, but
# its optional "init" subcommand installs gobind@latest. Never call init.
WRK="$(mktemp -d /tmp/offlinebridge-ios.XXXXXXXX)"
trap 'rm -rf -- "$WRK"' EXIT
export GOBIN="$WRK/bin"
export PATH="$GOBIN:$PATH"
MOBILE_VERSION="$(go list -mod=readonly -m -f '{{.Version}}' golang.org/x/mobile)"
[[ "$MOBILE_VERSION" == v0.0.0-20261210021432-8278c22f72ca ]] || { echo 'Unexpected gomobile version. Review the tool pin and rebuild.' >&2; exit 2; }
go mod verify
go install "golang.org/x/mobile/cmd/gomobile@$MOBILE_VERSION" "golang.org/x/mobile/cmd/gobind@$MOBILE_VERSION"
# Use a private staging module so upstream gomobile's generated replace
# directives never contain the account's checkout path.
for arch in arm64 amd64; do
  GOOS=ios GOARCH="$arch" CGO_ENABLED=1 python3 tools/stage-go-source.py --library ./mobile "$WRK/source"
done
# Keep each simulator architecture separate during upstream packaging:
# this pinned gomobile can pass the same simulator framework twice to
# xcodebuild when both simulator architectures are requested together.
# Combine the two actual binaries using Apple's own tools afterwards.
mkdir -p "$WRK/arm" "$WRK/intel" "$WRK/union"
(
  cd "$WRK/source"
  shared=(-iosversion=16.0 -trimpath "-ldflags=-s -w -buildid=")
  gomobile bind -target=ios/arm64,iossimulator/arm64 "${shared[@]}" -o "$WRK/arm/Mobile.xcframework" ./mobile
  gomobile bind -target=iossimulator/amd64 "${shared[@]}" -o "$WRK/intel/Mobile.xcframework" ./mobile
)
a="$WRK/arm/Mobile.xcframework/ios-arm64-simulator/Mobile.framework"
b="$WRK/intel/Mobile.xcframework/ios-x86_64-simulator/Mobile.framework"
diff -qr "$a/Headers" "$b/Headers"
diff -qr "$a/Modules" "$b/Modules"
/usr/bin/ditto "$a" "$WRK/union/Mobile.framework"
xcrun lipo -create "$a/Mobile" "$b/Mobile" -output "$WRK/union/combined"
mv "$WRK/union/combined" "$WRK/union/Mobile.framework/Mobile"
# Resolve Darwin's /tmp alias before passing these directories to Xcode.
WRK="$(cd "$WRK" && pwd -P)"
xcodebuild -create-xcframework -framework "$WRK/arm/Mobile.xcframework/ios-arm64/Mobile.framework" \
  -framework "$WRK/union/Mobile.framework" -output "$WRK/Mobile.xcframework"
python3 tools/apple-checks.py framework "$WRK/Mobile.xcframework"
/usr/bin/ditto "$WRK/Mobile.xcframework" "$OUT"
echo "Built $OUT"
