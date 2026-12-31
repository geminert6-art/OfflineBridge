#!/usr/bin/env bash
# Apple engineering gate; no Apple account, distribution signing or publication.
set -euo pipefail
[[ $# -eq 2 ]] || { echo "Usage: $0 mac|ios NEW-OUTPUT-DIRECTORY" >&2; exit 2; }
mode="$1"
case "$mode" in mac|ios) ;; *) echo 'Expected mac or ios.' >&2; exit 2;; esac
[[ "$(uname -s)" == Darwin ]] || { echo 'Apple native validation requires macOS and Xcode.' >&2; exit 2; }
ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
OUT="$2"
[[ ! -e "$OUT" && ! -L "$OUT" ]] || { echo 'Choose a new results directory.' >&2; exit 2; }
mkdir -p "$OUT"; OUT="$(cd "$OUT" && pwd -P)"
export GOTOOLCHAIN=local GOWORK=off PYTHONDONTWRITEBYTECODE=1
[[ "$(go env GOVERSION)" == go1.27.5 ]] || { echo 'Expected Go 1.27.5.' >&2; exit 2; }
test "$(uname -m)" = "${OB_EXPECT_ARCH:-$(uname -m)}"
xcodebuild -version
WORK="$(mktemp -d /tmp/offlinebridge-apple.XXXXXXXX)"
WORK="$(cd "$WORK" && pwd -P)"
UDID=''
cleanup() {
  if [[ -n "$UDID" ]]; then
    xcrun simctl shutdown "$UDID" >/dev/null 2>&1 || :
    xcrun simctl delete "$UDID" >/dev/null 2>&1 || :
  fi
  rm -rf -- "$WORK"
}
trap cleanup EXIT
# Darwin normally exposes /var, /tmp as aliases. These tests exercise strict
# user-root identity checks, not an OS alias supplied by the test harness.
export TMPDIR="$WORK/tmp"
mkdir -m 700 "$TMPDIR"
python3 "$ROOT/tools/package-source.py" --version apple-ci --out "$WORK/source.zip"
(umask 022; unzip -q "$WORK/source.zip" -d "$WORK/source")
SRC="$WORK/source/OfflineBridge-apple-ci"
cd "$SRC"
python3 tools/verify-source-tree.py --archive "$WORK/source.zip" --tree . --out "$WORK/before.json"
go mod verify
python3 tools/test-apple-checks.py
if [[ "$mode" == mac ]]; then
  # The native identity lifecycle and smoke check create real entries, but
  # only in this run's scratch keychain, never the developer's login keychain.
  python3 tools/apple-test-keychain.py bash -euo pipefail -c '
    work="$1"
    # Diagnose independent native gates in the same run. The bundle commands
    # below still run with errexit; do not put this shell or those scripts in
    # an if/|| context that would suppress their fail-fast error handling.
    core_failed=0
    run_core_gate() {
      local name="$1" rc
      shift
      if "$@"; then
        printf "PASS %s\n" "$name"
      else
        rc=$?
        printf "FAIL %s (exit %s)\n" "$name" "$rc" >&2
        core_failed=1
      fi
    }
    run_core_gate go-vet go vet ./...
    run_core_gate go-test go test -count=1 ./...
    run_core_gate go-race go test -race -count=1 ./internal/transfer ./internal/syncplan
    bash platform/macos/build.sh --output "$work/mac"
    # Run the app from the exact archive uploaded to the reviewer, not the
    # pre-archive bundle (lost resource/signature bytes must fail this gate).
    /usr/bin/ditto -x -k "$work/mac/OfflineBridge-macOS-universal.zip" "$work/mac-extracted"
    app="$work/mac-extracted/OfflineBridge.app"
    for notice in LICENSE NOTICE THIRD_PARTY_NOTICES.txt; do
      cmp "$notice" "$app/Contents/Resources/$notice"
    done
    plutil -lint "$app/Contents/Info.plist"
    for exe in "$app/Contents/MacOS/OfflineBridge" "$app/Contents/Helpers/offlinebridge-core"; do
      xcrun lipo "$exe" -verify_arch arm64 x86_64
    done
    codesign --verify --deep --strict "$app"
    bash platform/macos/smoke.sh "$app"
    echo "PASS macOS bundle build and smoke"
    # A passing smoke cannot erase a failed native test. Returning nonzero
    # here also prevents any artifact copying/checksums/upload in this job.
    exit "$core_failed"
  ' -- "$WORK"
  test -s "$WORK/mac/OfflineBridge-macOS-universal.zip"
  unzip -tq "$WORK/mac/OfflineBridge-macOS-universal.zip"
  cp "$WORK/mac/OfflineBridge-macOS-universal.zip" "$OUT/"
else
  # Xcode and generated framework may create build/IDE metadata. Keep them in
  # a disposable working copy; the source archive itself stays verifiable.
  cp -R "$SRC" "$WORK/ios-project"
  (
    cd "$WORK/ios-project"
    bash tools/build-ios-binding.sh
    project=platform/ios/OfflineBridge.xcodeproj
    xb=(xcodebuild -project "$project" -scheme OfflineBridge -configuration Release -disableAutomaticPackageResolution)
    # No developer credentials or signing in CI. Never distribute this unsigned
    # hardware build as an installable IPA or an App Store release.
    "${xb[@]}" -destination 'generic/platform=iOS' -derivedDataPath "$WORK/device-derived" \
       CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO build
    device="$WORK/device-derived/Build/Products/Release-iphoneos/OfflineBridge.app"
    python3 tools/apple-checks.py app device "$device"
    /usr/bin/ditto -c -k --keepParent --norsrc "$device" "$OUT/OfflineBridge-iOS-device-UNSIGNED.zip"
  )
  selectors="$(xcrun simctl list --json | python3 tools/apple-checks.py sim-destination)"
  read -r device_type runtime <<< "$selectors"
  # A fresh disposable simulator, never a user's current device.
  created="$(xcrun simctl create "OfflineBridge-CI-$$" "$device_type" "$runtime")"
  [[ "$created" =~ ^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$ ]] || { echo 'Unexpected simulator identifier.' >&2; exit 1; }
  UDID="$created"
  xcrun simctl boot "$UDID"
  xcrun simctl bootstatus "$UDID" -b
  (
    cd "$WORK/ios-project"
    # Test the Debug app (so @testable imports work) and compile the unsigned
    # Release device variant above. Isolate suites so a missing UI test cannot
    # be mistaken for success merely because the unit tests ran.
    simopts=(-project platform/ios/OfflineBridge.xcodeproj -scheme OfflineBridge -configuration Debug
      -destination "platform=iOS Simulator,id=$UDID" -derivedDataPath "$WORK/sim-derived"
      -parallel-testing-enabled NO -disableAutomaticPackageResolution)
    xcodebuild "${simopts[@]}" build-for-testing
    for target in OfflineBridgeTests OfflineBridgeUITests; do
      minimum=1
      [[ "$target" != OfflineBridgeTests ]] || minimum=5
      xcodebuild "${simopts[@]}" "-only-testing:$target" \
        -resultBundlePath "$WORK/$target.xcresult" test-without-building
      xcrun xcresulttool get test-results summary --path "$WORK/$target.xcresult" \
        | python3 tools/apple-checks.py test-summary --minimum "$minimum" > "$OUT/$target-counts.json"
    done
    # The downloadable simulator build is a clean Release app, not a host
    # containing XCTest plug-ins. Smoke-launch the exact archived bytes.
    xcodebuild -project platform/ios/OfflineBridge.xcodeproj -scheme OfflineBridge -configuration Release \
      -destination "platform=iOS Simulator,id=$UDID" -derivedDataPath "$WORK/sim-release" \
      -disableAutomaticPackageResolution build
    sim="$WORK/sim-release/Build/Products/Release-iphonesimulator/OfflineBridge.app"
    /usr/bin/ditto -c -k --keepParent --norsrc "$sim" "$OUT/OfflineBridge-iOS-SIMULATOR.zip"
    /usr/bin/ditto -x -k "$OUT/OfflineBridge-iOS-SIMULATOR.zip" "$WORK/sim-extracted"
    sim="$WORK/sim-extracted/OfflineBridge.app"
    python3 tools/apple-checks.py app sim "$sim"
    xcrun simctl terminate "$UDID" org.offlinebridge.ios >/dev/null 2>&1 || :
    xcrun simctl install "$UDID" "$sim"
    xcrun simctl launch "$UDID" org.offlinebridge.ios >/dev/null
    xcrun simctl terminate "$UDID" org.offlinebridge.ios
  )
fi
python3 tools/verify-source-tree.py --archive "$WORK/source.zip" --tree . --out "$OUT/source-concordance.json"
cmp "$WORK/before.json" "$OUT/source-concordance.json"
{
  echo "mode: $mode"; echo "architecture: $(uname -m)"; echo "macOS: $(sw_vers -productVersion)"
  echo "Go: $(go env GOVERSION)"; xcodebuild -version
  echo 'Scope: an engineering build; no notarization, App Store signing, or physical-device test.'
} > "$OUT/BUILD.txt"
(cd "$OUT" && shasum -a 256 *.zip > SHA256SUMS.txt && shasum -a 256 -c SHA256SUMS.txt)
