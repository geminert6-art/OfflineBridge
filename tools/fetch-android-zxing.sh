#!/usr/bin/env bash
set -euo pipefail
. "$(dirname -- "$0")/cloud-env.sh"
url='https://repo.maven.apache.org/maven2/com/google/zxing/core/3.5.3/core-3.5.3.jar'
pin='8d8064c1636fdaef7189dd9055c7d59950a8940a12f2293956446ec3c109fd82'
jar="${OB_ZXING_JAR:-$OB_TOOLS/android-zxing/core-3.5.3.jar}"
verify() { python3 - "$1" "$pin" <<'PY'
import hashlib,sys
from pathlib import Path
p=Path(sys.argv[1]); wanted=sys.argv[2]
if not p.is_file() or p.stat().st_size!=607650 or hashlib.sha256(p.read_bytes()).hexdigest()!=wanted:
    raise SystemExit('ZXing Core 3.5.3 SHA-256/length mismatch; refusing build')
PY
}
if [[ ! -f "$jar" ]]; then
    if [[ -n "${OB_ZXING_JAR:-}" ]]; then echo 'OB_ZXING_JAR does not exist' >&2; exit 2; fi
    command -v curl >/dev/null || { echo 'curl required for first ZXing fetch; alternatively supply verified OB_ZXING_JAR' >&2; exit 2; }
    mkdir -p "$(dirname -- "$jar")";tmp="$(mktemp "$(dirname -- "$jar")/.zxing.XXXXXXXX")";trap 'rm -f -- "$tmp"' EXIT
    curl --proto '=https' --proto-redir '=https' --fail --silent --show-error --location --connect-timeout 20 --max-time 180 "$url" -o "$tmp"
    verify "$tmp";mv -f -- "$tmp" "$jar";trap - EXIT
fi
verify "$jar"
python3 -c 'import pathlib,sys; print(pathlib.Path(sys.argv[1]).resolve())' "$jar"
