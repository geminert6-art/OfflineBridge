#!/usr/bin/env bash
# Synthetic test of actual installed Android product via separate instrumentation.
set -euo pipefail
cd "$(dirname "$0")/../../..";source tools/cloud-env.sh
SERIAL="${OB_ANDROID_EMULATOR_SERIAL:-emulator-5584}"
[[ "$SERIAL" =~ ^emulator-[0-9]+$ ]]||{ echo 'Use a disposable emulator serial.';exit 2; }
ADB="$ANDROID_HOME/platform-tools/adb";D=("$ADB" -s "$SERIAL");[[ "$("${D[@]}" shell getprop ro.kernel.qemu|tr -d '\r')" == 1 ]]||{ echo 'Refusing non-emulator device.';exit 2; }
SRC="$PWD/qa/android/instrumentation";WORK="$(mktemp -d "$OB_TOOLS/android-virtual-XXXXXXXX")";chmod 700 "$WORK";export OB_HOST_RUN="$WORK";touch "$WORK/.offlinebridge-qa";mkdir -m700 "$WORK/state" "$WORK/inbox" "$WORK/sync"
OUT="${OB_ANDROID_QA_OUT:-$PWD/qa/android/evidence}";mkdir -p "$OUT";LOG="$WORK/instrumentation.log"
SYNC="${OB_ANDROID_SYNC_SCENARIO:-true}";SKIP_MIRROR="${OB_SKIP_MIRROR:-false}";QR="${OB_ANDROID_QR_SCENARIO:-false}";ADVANCED="${OB_ANDROID_ADVANCED_SCENARIO:-false}"
python3 - "$WORK" <<'PY'
from pathlib import Path
import sys
p=Path(sys.argv[1]);p.joinpath('host-to-android.txt').write_bytes(b'OfflineBridge virtual-network peer test\n'+b'Synthetic host file, no user data.\n'*64)
PY
go build -buildvcs=false -o "$WORK/host-peer" ./cmd/offlinebridge
HOSTPID="";INSPID="";FORWARD=""
cleanup(){ [[ -z "$INSPID" ]]||kill "$INSPID" 2>/dev/null||true;[[ -z "$HOSTPID" ]]||kill "$HOSTPID" 2>/dev/null||true;[[ -z "$FORWARD" ]]||"${D[@]}" forward --remove "tcp:$FORWARD" >/dev/null 2>&1||true; }
trap cleanup EXIT INT TERM
"$WORK/host-peer" --state-dir "$WORK/state" --inbox "$WORK/inbox" --name LinuxNativeQA --listen 0.0.0.0:0 --disable-discovery --no-open --ready-file "$WORK/ready.json" >"$WORK/host.log" 2>&1 & HOSTPID=$!
for _ in $(seq 1 30);do [[ -s "$WORK/ready.json" ]]&&break;sleep 1;done;[[ -s "$WORK/ready.json" ]]
ctl(){ python3 "$SRC/hostctl.py" "$@"; };ctl init;ctl invite
INVITE=$(python3 - "$WORK/invite.json" <<'PY'
import sys,base64
print(base64.urlsafe_b64encode(open(sys.argv[1],'rb').read()).decode().rstrip('='))
PY
); INBOUND_SHA=$(sha256sum "$WORK/host-to-android.txt"|cut -d' ' -f1); TAG="virtual$(date +%s)"
timeout 1800 "${D[@]}" shell am instrument -w -e runTag "$TAG" -e skipMirror "$SKIP_MIRROR" -e syncScenario "$SYNC" -e qrScenario "$QR" -e advancedScenario "$ADVANCED" -e hostInviteB64 "$INVITE" -e inboundName host-to-android.txt -e inboundSHA "$INBOUND_SHA" org.offlinebridge.app.qa/.NativeSmoke > "$LOG" 2>&1 & INSPID=$!
waitlog(){ local pattern="$1" sec="$2";for ((n=0;n<sec;n+=2));do if grep -q "$pattern" "$LOG";then return 0;fi;if ! kill -0 "$INSPID" 2>/dev/null;then tail -40 "$LOG";return 1;fi;sleep 2;done;echo "Timed out: $pattern";tail -40 "$LOG";return 1; }
waitlog PAIR_REQUEST_SENT_AWAIT_HOST_APPROVAL 240
PEER=$(tr -d '\r' < "$LOG"|grep -E 'testDeviceFingerprint=[0-9a-f]{64}$'|tail -1|sed 's/.*=//');ADDRESS=$(grep -E 'testPeerAddress=' "$LOG"|tail -1|sed 's/.*=//'|tr -d '\r');[[ "$PEER" =~ ^[0-9a-f]{64}$ ]];GUESTPORT="${ADDRESS##*:}";[[ "$GUESTPORT" =~ ^[0-9]+$ ]]
for _ in $(seq 1 45);do if ctl state > "$WORK/state-poll.json" && python3 - "$WORK/state-poll.json" "$PEER" <<'PY'
import json,sys
s=json.load(open(sys.argv[1]));sys.exit(0 if any(p['id']==sys.argv[2] and p['status']=='pending' and p['direction']=='incoming' for p in s.get('pairRequests',[])) else 1)
PY
then break;fi;sleep 2;done
ctl approve "$PEER";waitlog VIRTUAL_PAIR_PASS 180;FORWARD=$("${D[@]}" forward tcp:0 "tcp:$GUESTPORT"|tr -d '\r');[[ "$FORWARD" =~ ^[0-9]+$ ]];ctl update "$PEER" "127.0.0.1:$FORWARD"
find_offer(){ local name="$1" hash="$2" profile="$3" wanted="$4" offer;for _ in $(seq 1 120);do ctl state > "$WORK/state-poll.json";offer=$(python3 - "$WORK/state-poll.json" "$PEER" "$name" "$hash" "$profile" "$wanted" <<'PY'
import json,sys
s=json.load(open(sys.argv[1]));
for o in s.get('offers',[]):
 f=o.get('files',[])
 if o.get('peerId')==sys.argv[2] and o.get('status')==sys.argv[6] and o.get('profile','')==sys.argv[5] and len(f)==1 and f[0].get('path')==sys.argv[3] and f[0].get('sha256')==sys.argv[4]:print(o['id']);break
PY
);[[ -n "$offer" ]]&&{ echo "$offer";return 0; };sleep 2;done;return 1; }
waitlog ANDROID_OFFER_SENT_AWAIT_HOST_ACCEPT 120
OUT_SHA=$(python3 - <<'PY'
import hashlib
print(hashlib.sha256(bytes((i*17+3)%256 for i in range(32768))).hexdigest())
PY
);OFFER=$(find_offer android-native-smoke.bin "$OUT_SHA" "" pending);ctl accept "$OFFER";waitlog ANDROID_TO_HOST_PASS 240
python3 - "$WORK/inbox/android-native-smoke.bin" <<'PY'
import sys,hashlib
expected=bytes((i*17+3)%256 for i in range(32768));actual=open(sys.argv[1],'rb').read();assert actual==expected;print('HOST_RECEIVED_32768_SHA256',hashlib.sha256(actual).hexdigest())
PY
ctl send "$PEER" "$WORK/host-to-android.txt";waitlog HOST_TO_ANDROID_PASS 240
if [[ "$SYNC" == true ]];then
 waitlog SYNC_LINK_CREATED_AWAIT_HOST 180;printf 'OfflineBridge common synthetic sync version 1\n' > "$WORK/sync/sync-native-canary.txt"
 if [[ "$ADVANCED" == true ]];then mkdir "$WORK/sync/private";printf 'Synthetic excluded host file\n' > "$WORK/sync/private/host-only.txt";ctl profile-add "$PEER" "$WORK/sync" 'Native sync smoke' private;else ctl link "$PEER" "$WORK/sync";fi
 waitlog SYNC_COMMON_BASELINE_PASS 180;printf 'OfflineBridge updated synthetic sync version 2\n' > "$WORK/sync/sync-native-canary.txt";waitlog SYNC_PULL_QUEUED 180;waitlog ANDROID_LINKED_FOLDER_REPLACE_RESTORE_PASS 300;waitlog SYNC_OUTBOUND_QUEUED 180
 ADD_SHA=$(printf 'OfflineBridge synthetic Android linked-folder new file\n'|sha256sum|cut -d' ' -f1);OFFER=$(find_offer android-native-sync-added.txt "$ADD_SHA" 'Native sync smoke' pending);ctl accept "$OFFER";waitlog ANDROID_OUTBOUND_SYNC_TRANSFER_PASS 240;COMPLETED=$(find_offer android-native-sync-added.txt "$ADD_SHA" 'Native sync smoke' completed);[[ "$COMPLETED" == "$OFFER" ]];ctl review-commit "$COMPLETED" android-native-sync-added.txt "$ADD_SHA";[[ "$(sha256sum "$WORK/sync/android-native-sync-added.txt"|cut -d' ' -f1)" == "$ADD_SHA" ]];echo "HOST_LINKED_FOLDER_ADD_SHA256 $ADD_SHA"
 if [[ "$ADVANCED" == true ]];then waitlog ANDROID_LOCAL_RECOVERY_AND_EXCLUSIONS_PASS 300;[[ ! -e "$WORK/sync/private/local-only.txt" ]];[[ "$(cat "$WORK/sync/private/host-only.txt")" == 'Synthetic excluded host file' ]];echo HOST_MATCHING_EXCLUDED_PATHS_PRESERVED;fi
fi
wait "$INSPID";INSPID="";grep -q ANDROID_NATIVE_SMOKE_PASS "$LOG";grep -E '^INSTRUMENTATION_(STATUS|RESULT|CODE):' "$LOG"|sed -E 's/(testDeviceFingerprint=)[0-9a-f]{64}/\1[test fingerprint]/' > "$OUT/virtual-instrumentation-$(date +%s).txt";echo 'VIRTUAL_ANDROID_HOST_BACKEND_PASS'
