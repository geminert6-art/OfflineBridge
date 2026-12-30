#!/usr/bin/env bash
# Build a standalone signed APK with the Android SDK, JDK, Go Mobile and the NDK.
# See platform/android/BUILDING.md or tools/BUILD.md. No SDK manager or Gradle cache at runtime.
set -euo pipefail
. "$(dirname -- "$0")/cloud-env.sh"
cd "$OB_ROOT"
export GOFLAGS="${GOFLAGS:+$GOFLAGS }-buildvcs=false"
# gomobile can introduce ephemeral staging module dependencies; disallow automatic toolchain swaps.
export GOTOOLCHAIN=local
VERSION="${VERSION:-1.0.0-rc.1}"; CODE="${VERSION_CODE:-1}"; MIN="${OB_MIN_API:-26}"; SDK="${OB_COMPILE_API:-36}"; TARGET="${OB_TARGET_API:-36}"
OUT="${OB_OUT:-$OB_ROOT/dist}"; APP="${OB_ANDROID_MAIN:-$OB_ROOT/platform/android/app/src/main}"; BINDING="${OB_MOBILE_PACKAGE:-./mobile}"
: "${ANDROID_HOME:?set ANDROID_HOME to Android SDK directory}"; : "${JAVA_HOME:?set JAVA_HOME to a JDK}"
BT="$ANDROID_HOME/build-tools/${ANDROID_BUILD_TOOLS:-36.0.0}"; PLATFORM="$ANDROID_HOME/platforms/android-$SDK/android.jar"
JAVAC="$JAVA_HOME/bin/javac"; JAR="$JAVA_HOME/bin/jar"
for t in go gomobile gobind python3 unzip; do command -v "$t" >/dev/null || { echo "Missing build dependency: $t" >&2; exit 2; }; done
for x in "$BT/aapt2" "$BT/zipalign" "$BT/apksigner" "$BT/d8" "$JAVAC" "$JAR"; do test -x "$x" || { echo "Missing $x" >&2; exit 2; }; done
for x in "$PLATFORM" "$APP/AndroidManifest.xml"; do test -f "$x" || { echo "Missing $x" >&2; exit 2; }; done
case "$VERSION" in *[!0-9A-Za-z.+_-]*|'') echo "Invalid VERSION" >&2; exit 2;; esac
for number in "$CODE" "$MIN" "$SDK" "$TARGET"; do case "$number" in *[!0-9]*|'') echo "Invalid numeric version" >&2; exit 2;; esac; done
# Unique workdir avoids stale .class files or accidental result sharing across builds.
mkdir -p "$OUT"; WRK="$(mktemp -d /tmp/offlinebridge-android.XXXXXXXX)"; trap 'rm -rf -- "$WRK"' EXIT
mkdir -p "$WRK/res-src" "$WRK/gen" "$WRK/classes" "$WRK/dex" "$WRK/aar"
if [[ -n "${OB_PREBUILT_AAR:-}" ]]; then
 cp "$OB_PREBUILT_AAR" "$WRK/bridge.aar"
else
 # Upstream gomobile writes a local replace of the module into build metadata, even
 # with -trimpath. Build from selected source inputs in a generic /tmp staging tree.
 # This prevents a private checkout path appearing in package bytes.
 TARGETS="${OB_ABIS:-android/arm64,android/amd64}"
 IFS=',' read -r -a ABILIST <<< "$TARGETS"
 for abi in "${ABILIST[@]}"; do
  case "$abi" in android/arm64|android/amd64|android/arm|android/386) ;; *) echo 'Invalid Android binding target' >&2;exit 2;; esac
  LIBRARY_DIR="$(GOOS=android GOARCH="${abi#android/}" CGO_ENABLED=1 python3 tools/stage-go-source.py --library "$BINDING" "$WRK/source")"
 done
 (cd "$WRK/source" && gomobile bind -trimpath -ldflags='-s -w -buildid=' -target="$TARGETS" -androidapi="$MIN" -o "$WRK/bridge.aar" "./$LIBRARY_DIR")
fi
unzip -q "$WRK/bridge.aar" -d "$WRK/aar"; test -s "$WRK/aar/classes.jar"
# Reject an AAR from a private checkout or a mismatched prebuilt archive.
python3 - "$WRK/aar/jni" "$OB_ROOT" <<'PYCODE'
from pathlib import Path
import os,re,subprocess,sys
prefixes=[Path(v).resolve().as_posix().encode() for v in [sys.argv[2],os.environ.get('HOME',''),os.environ.get('OB_TOOLS','')] if v and len(Path(v).resolve().as_posix())>5]
for f in Path(sys.argv[1]).glob('*/*.so'):
 data=f.read_bytes()
 if any(p and p in data for p in prefixes):
  raise SystemExit('Native Android library contains a private build path. Rebuild using the standard staged-source procedure.')
 info=subprocess.check_output(['go','version','-m',str(f)],text=True)
 for line in info.splitlines():
  fields=line.strip().split('\t')
  if fields[0]=='=>' and len(fields)>1 and fields[1].startswith('/'):
   if not re.fullmatch(r'/tmp/offlinebridge-android\.[A-Za-z0-9]+/source',fields[1]):
    raise SystemExit('Native Android module replacement metadata is not from the standard private-path-free staging procedure.')
PYCODE
opts=(--manifest "$APP/AndroidManifest.xml" -I "$PLATFORM" --java "$WRK/gen" --min-sdk-version "$MIN" --target-sdk-version "$TARGET" --version-code "$CODE" --version-name "$VERSION" --replace-version)
mkdir -p "$WRK/assets/offlinebridge-notices"
if [[ -d "$APP/assets" ]]; then cp -R "$APP/assets/." "$WRK/assets/"; fi
test -f "$OB_ROOT/LICENSE" || { echo 'Missing project LICENSE' >&2; exit 2; }
test -f "$OB_ROOT/THIRD_PARTY_NOTICES.txt" || { echo 'Missing third-party notices' >&2; exit 2; }
cp "$OB_ROOT/LICENSE" "$WRK/assets/offlinebridge-notices/LICENSE.txt"
cp "$OB_ROOT/THIRD_PARTY_NOTICES.txt" "$WRK/assets/offlinebridge-notices/THIRD_PARTY_NOTICES.txt"
opts+=(-A "$WRK/assets")
if [[ -d "$APP/res" ]] && [[ -n "$(find "$APP/res" -type f -print -quit)" ]]; then
 "$BT/aapt2" compile --dir "$APP/res" -o "$WRK/res.zip"
 opts+=("$WRK/res.zip")
fi
"$BT/aapt2" link "${opts[@]}" -o "$WRK/resources.apk"
# Compile Java 8 language/API surface with Android platform definitions.
# JDK supplies LambdaMetafactory for javac; D8 desugars for Android min-api.
mapfile -d '' -t javafiles < <(find "$APP/java" "$WRK/gen" -type f -name '*.java' -print0)
if (( ${#javafiles[@]} == 0 )); then echo 'No Android Java sources' >&2; exit 2; fi
ZXING="$(bash tools/fetch-android-zxing.sh)"
cp -- "$ZXING" "$WRK/zxing-core.jar"
OB_ZXING_JAR="$WRK/zxing-core.jar" bash tools/fetch-android-zxing.sh >/dev/null
"$JAVAC" -encoding UTF-8 --release 8 -Xlint:-options -classpath "$PLATFORM:$WRK/aar/classes.jar:$WRK/zxing-core.jar" -d "$WRK/classes" "${javafiles[@]}"
"$JAR" --create --file "$WRK/classes.jar" -C "$WRK/classes" .
"$BT/d8" --release --min-api "$MIN" --lib "$PLATFORM" --output "$WRK/dex" "$WRK/classes.jar" "$WRK/aar/classes.jar" "$WRK/zxing-core.jar"
# Native libraries are stored uncompressed and 16 KiB aligned (Android 15+).
python3 - "$WRK" <<'PY'
from pathlib import Path
import sys,zipfile
p=Path(sys.argv[1])
with zipfile.ZipFile(p/'resources.apk') as inp,zipfile.ZipFile(p/'unsigned.apk','w') as dst:
 for i in inp.infolist():dst.writestr(i,inp.read(i))
 def add(f,name,method=zipfile.ZIP_DEFLATED):
  i=zipfile.ZipInfo(name, (1980,1,1,0,0,0)); i.compress_type=method; i.external_attr=0o644<<16
  dst.writestr(i,f.read_bytes())
 dex=sorted((p/'dex').glob('classes*.dex')); libs=sorted((p/'aar'/'jni').glob('*/*.so'))
 if not dex or not libs:raise SystemExit('Refusing to build an incomplete APK')
 for f in dex:add(f,f.name)
 for f in libs:add(f,'lib/'+f.parent.name+'/'+f.name,zipfile.ZIP_STORED)
PY
"$BT/zipalign" -f -P 16 4 "$WRK/unsigned.apk" "$WRK/aligned.apk"
MODE="${OB_ANDROID_SIGNING:-development}"; if [[ "$MODE" == release ]]; then
 : "${OB_KEYSTORE:?release requires path to private OB_KEYSTORE}"; : "${OB_KEY_ALIAS:?release requires OB_KEY_ALIAS}"; : "${OB_KEYSTORE_PASS:?set secret OB_KEYSTORE_PASS externally}"
 if [[ -z "${OB_KEY_PASS:-}" ]]; then export OB_KEY_PASS="$OB_KEYSTORE_PASS"; fi
 export OB_KEYSTORE_PASS OB_KEY_PASS
elif [[ "$MODE" == development ]]; then
 # Disposable/test identity, not a production identity; explicitly named and never packaged.
 umask 077
 PRIV="${OB_DEVELOPMENT_KEYS:-$OB_TOOLS/private/android-development}"; mkdir -p "$PRIV"
 OB_KEYSTORE="$PRIV/offlinebridge-development.p12"; OB_KEY_ALIAS=offlinebridge-development
 # Cooperative lock allows parallel signing without corrupting identity.
 python3 - "$PRIV" "$JAVA_HOME/bin/keytool" <<'PY'
from pathlib import Path
import fcntl,os,secrets,subprocess,sys
p=Path(sys.argv[1]);key=p/'offlinebridge-development.p12';pw=p/'password'
with (p/'.sign.lock').open('a') as lock:
 fcntl.flock(lock,fcntl.LOCK_EX)
 if key.exists() and not pw.exists():raise SystemExit('Development keystore has no password; not replacing it')
 if not key.exists():
  if not pw.exists():pw.write_text(secrets.token_urlsafe(40))
  env={**os.environ,'OB_PRIVATE_PASS':pw.read_text().strip()}
  subprocess.run([sys.argv[2],'-genkeypair','-storetype','PKCS12','-keystore',str(key),'-storepass:env','OB_PRIVATE_PASS','-keypass:env','OB_PRIVATE_PASS','-alias','offlinebridge-development','-keyalg','RSA','-keysize','3072','-validity','3650','-dname','CN=OfflineBridge Development Test Key, O=OfflineBridge'],check=True,env=env)
PY
 export OB_KEYSTORE_PASS="$(cat "$PRIV/password")" OB_KEY_PASS="$(cat "$PRIV/password")"
else echo 'OB_ANDROID_SIGNING must be development or release' >&2; exit 2; fi
dest="$OUT/OfflineBridge-$VERSION-android.apk"
"$BT/apksigner" sign --ks "$OB_KEYSTORE" --ks-key-alias "$OB_KEY_ALIAS" --ks-pass env:OB_KEYSTORE_PASS --key-pass env:OB_KEY_PASS --v1-signing-enabled false --v2-signing-enabled true --v3-signing-enabled true --v4-signing-enabled false --out "$WRK/signed.apk" "$WRK/aligned.apk"
"$BT/apksigner" verify --min-sdk-version "$MIN" --verbose --print-certs "$WRK/signed.apk"
"$BT/zipalign" -c -P 16 4 "$WRK/signed.apk"
cp "$WRK/signed.apk" "$dest"; chmod 644 "$dest"
echo "Built $dest (signing profile: $MODE)"
