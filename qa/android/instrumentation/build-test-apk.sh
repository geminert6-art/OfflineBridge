#!/usr/bin/env bash
# TEST-ONLY instrumentation, same development signature as local product build.
# Do not place its APK or private signing materials in release artifacts.
set -euo pipefail
cd "$(dirname "$0")/../../.."
source tools/cloud-env.sh
: "${ANDROID_HOME:?}" "${JAVA_HOME:?}"
BT="$ANDROID_HOME/build-tools/36.0.0"
PLATFORM="$ANDROID_HOME/platforms/android-36/android.jar"
SRC="$PWD/qa/android/instrumentation"
OUT="${OB_ANDROID_TEST_OUT:-$OB_TOOLS/android-candidate/OfflineBridge-native-smoke-test.apk}"
KEYDIR="${OB_DEVELOPMENT_KEYS:-$OB_TOOLS/private/android-development}"
[[ -f "$KEYDIR/offlinebridge-development.p12" && -f "$KEYDIR/password" ]] || { echo "Build the locally development-signed product first.";exit 1; }
WRK="$(mktemp -d)";trap 'rm -rf -- "$WRK"' EXIT
mkdir -p "$WRK/classes" "$WRK/dex" "$(dirname "$OUT")"
"$BT/aapt2" link --manifest "$SRC/AndroidManifest.xml" -I "$PLATFORM" --min-sdk-version 26 --target-sdk-version 36 --version-code 1 --version-name qa-1 -o "$WRK/resources.apk"
"$JAVA_HOME/bin/javac" --release 8 -Xlint:-options -encoding UTF-8 -classpath "$PLATFORM" -d "$WRK/classes" "$SRC/src/org/offlinebridge/app/qa/NativeSmoke.java"
"$JAVA_HOME/bin/jar" --create --file "$WRK/classes.jar" -C "$WRK/classes" .
"$BT/d8" --release --min-api 26 --lib "$PLATFORM" --output "$WRK/dex" "$WRK/classes.jar"
python3 - "$WRK" <<'PY'
import sys,zipfile
from pathlib import Path
p=Path(sys.argv[1])
with zipfile.ZipFile(p/'resources.apk') as z,zipfile.ZipFile(p/'unsigned.apk','w') as out:
 for i in z.infolist():out.writestr(i,z.read(i))
 for f in (p/'dex').glob('classes*.dex'):out.write(f,f.name,zipfile.ZIP_DEFLATED)
PY
"$BT/zipalign" -f 4 "$WRK/unsigned.apk" "$WRK/aligned.apk"
export OB_TEST_PASSWORD="$(cat "$KEYDIR/password")"
"$BT/apksigner" sign --ks "$KEYDIR/offlinebridge-development.p12" --ks-key-alias offlinebridge-development --ks-pass env:OB_TEST_PASSWORD --key-pass env:OB_TEST_PASSWORD --v1-signing-enabled false --v2-signing-enabled true --v3-signing-enabled true --out "$OUT" "$WRK/aligned.apk"
unset OB_TEST_PASSWORD
"$BT/apksigner" verify --min-sdk-version 26 "$OUT"
echo "Test-only APK built: $OUT"
