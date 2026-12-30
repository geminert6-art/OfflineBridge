#!/usr/bin/env bash
# Source this from the project root or source by path. No downloads or machine-wide writes.
_OB_ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
export OB_ROOT="$_OB_ROOT"
export OB_TOOLS="${OB_TOOLS:-$OB_ROOT/.toolchain}"
if test -x "$OB_TOOLS/go/bin/go"; then export PATH="$OB_TOOLS/go/bin:$PATH"; fi
if test -x "$OB_TOOLS/jdk/bin/java"; then export JAVA_HOME="${JAVA_HOME:-$OB_TOOLS/jdk}"; fi
if test -d "$OB_TOOLS/android-sdk"; then export ANDROID_HOME="${ANDROID_HOME:-$OB_TOOLS/android-sdk}"; fi
if test -n "${JAVA_HOME:-}"; then export PATH="$JAVA_HOME/bin:$PATH"; fi
if test -n "${ANDROID_HOME:-}"; then
 export ANDROID_SDK_ROOT="${ANDROID_SDK_ROOT:-$ANDROID_HOME}"
 if test -d "$ANDROID_HOME/ndk/28.2.13676358"; then export ANDROID_NDK_HOME="${ANDROID_NDK_HOME:-$ANDROID_HOME/ndk/28.2.13676358}"; fi
 export PATH="$ANDROID_HOME/platform-tools:$ANDROID_HOME/build-tools/36.0.0:$PATH"
fi
export GOPATH="${GOPATH:-$OB_TOOLS/gopath}" GOCACHE="${GOCACHE:-$OB_TOOLS/gocache}" GOTOOLCHAIN="${GOTOOLCHAIN:-local}"
export PATH="$GOPATH/bin:$PATH"
if test -x "$OB_TOOLS/nsis/usr/bin/makensis"; then
 export PATH="$OB_TOOLS/nsis/usr/bin:$PATH" NSISDIR="${NSISDIR:-$OB_TOOLS/nsis/usr/share/nsis}"
fi
if test -d "$OB_TOOLS/mingw/usr/bin"; then export PATH="$OB_TOOLS/mingw/usr/bin:$PATH"; fi
if test -x "$OB_TOOLS/test-runners/usr/lib/7zip/7z"; then export PATH="$OB_TOOLS/test-runners/usr/lib/7zip:$PATH"; fi
unset _OB_ROOT
# Non-checkout source archives and cloud scratch folders should produce the same binary.
# Module sums still verify dependencies; builds must never download another Go toolchain silently.
