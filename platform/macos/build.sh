#!/usr/bin/env bash
# Build a universal, ad hoc signed development app. No credentials, notarization,
# package manager, shell downloads or installed helper service are required.
set -euo pipefail
if [[ $(uname -s) != Darwin ]]; then echo 'A Mac with Xcode command line tools is required.' >&2; exit 1; fi
if [[ $# != 2 || $1 != --output || -z $2 ]]; then echo 'Usage: bash platform/macos/build.sh --output <empty-directory>' >&2; exit 2; fi
root=$(cd "$(dirname "$0")/../.." && pwd -P); out=$2
mkdir -p "$out"; out=$(cd "$out" && pwd -P)
if [[ $out == / || -n $(ls -A "$out") ]]; then echo 'Choose a new, empty output folder; no existing artifacts are overwritten.' >&2; exit 2; fi
work=$(mktemp -d "$out/.mac-build.XXXXXXXX"); trap 'rm -rf "$work"' EXIT
app="$work/OfflineBridge.app"; mac="$root/platform/macos"; sdk=$(xcrun --sdk macosx --show-sdk-path)
cc=$(xcrun --sdk macosx --find clang); swift=$(xcrun --sdk macosx --find swiftc); lipo=$(xcrun --find lipo)
mkdir -p "$app/Contents/MacOS" "$app/Contents/Helpers" "$app/Contents/Resources" "$work/icon.iconset"
cp "$mac/Info.plist" "$app/Contents/Info.plist"; plutil -lint "$app/Contents/Info.plist"
cp "$root/LICENSE" "$root/NOTICE" "$root/THIRD_PARTY_NOTICES.txt" "$mac/README.md" "$app/Contents/Resources/"
cd "$root"
export GOTOOLCHAIN=local MACOSX_DEPLOYMENT_TARGET=13.0
for arch in arm64 x86_64; do
  goarch=$arch; if [[ $arch == x86_64 ]]; then goarch=amd64; fi
  CGO_ENABLED=1 GOOS=darwin GOARCH="$goarch" CC="$cc" \
    CGO_CFLAGS="-arch $arch -isysroot $sdk -mmacosx-version-min=13.0" \
    CGO_LDFLAGS="-arch $arch -isysroot $sdk -mmacosx-version-min=13.0" \
    go build -mod=readonly -trimpath -buildvcs=false -o "$work/core-$arch" ./cmd/offlinebridge
  "$swift" -swift-version 5 -O -target "$arch-apple-macosx13.0" -sdk "$sdk" \
    "$mac/Sources/LocalSession.swift" "$mac/Sources/main.swift" \
    -framework AppKit -framework WebKit -o "$work/shell-$arch"
done
"$lipo" -create "$work/core-arm64" "$work/core-x86_64" -output "$app/Contents/Helpers/offlinebridge-core"
"$lipo" -create "$work/shell-arm64" "$work/shell-x86_64" -output "$app/Contents/MacOS/OfflineBridge"
for binary in "$app/Contents/MacOS/OfflineBridge" "$app/Contents/Helpers/offlinebridge-core"; do
  "$lipo" -verify_arch arm64 x86_64 "$binary"
done
"$swift" -swift-version 5 -O -sdk "$sdk" "$mac/icon.swift" -o "$work/make-icon"
"$work/make-icon" "$work/source.png"
for px in 16 32 128 256 512; do
  for scale in 1 2; do
    suffix=''; if [[ $scale == 2 ]]; then suffix='@2x'; fi
    sips -s format png -z "$((px*scale))" "$((px*scale))" "$work/source.png" --out "$work/icon.iconset/icon_${px}x${px}${suffix}.png" >/dev/null
  done
done
iconutil -c icns "$work/icon.iconset" -o "$app/Contents/Resources/OfflineBridge.icns"
# Sign from the inside out, never --deep as a substitute for signing children.
/usr/bin/codesign --force --sign - --timestamp=none "$app/Contents/Helpers/offlinebridge-core"
/usr/bin/codesign --force --sign - --timestamp=none "$app"
/usr/bin/codesign --verify --deep --strict "$app"
/usr/bin/ditto -c -k --keepParent --sequesterRsrc "$app" "$work/OfflineBridge-macOS-universal.zip"
# Produce complete outputs only; never modify a user's installed app.
mv "$app" "$out/OfflineBridge.app"; mv "$work/OfflineBridge-macOS-universal.zip" "$out/OfflineBridge-macOS-universal.zip"
echo 'Ready: OfflineBridge.app and OfflineBridge-macOS-universal.zip (ad hoc development build).'
