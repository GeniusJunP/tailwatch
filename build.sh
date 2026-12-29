#!/usr/bin/env bash
# Builds the gomobile AAR and the non-debuggable release APK, signed with the local debug keystore.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")" && pwd)"
ANDROID_DIR="$ROOT_DIR/android"
SDK_DIR="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
NDK_VERSION="$(sed -n 's/^tailwatch\.ndkVersion=//p' "$ANDROID_DIR/gradle.properties")"
export ANDROID_HOME="$SDK_DIR"
export ANDROID_NDK_HOME="$SDK_DIR/ndk/$NDK_VERSION"
if [[ ! -d "$ANDROID_NDK_HOME" ]]; then
  echo "NDK $NDK_VERSION not found at $ANDROID_NDK_HOME (install it with sdkmanager \"ndk;$NDK_VERSION\")" >&2
  exit 1
fi

echo "Building tsbridge.aar with gomobile bind..."
(
  cd "$ROOT_DIR/go"
  # gomobile and gobind versions come from the tool directives in go.mod.
  GOBIN="$ROOT_DIR/go/.bin" go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
  mkdir -p "$ANDROID_DIR/app/libs"
  PATH="$ROOT_DIR/go/.bin:$PATH" gomobile bind \
    -target=android/arm -androidapi=30 \
    -tags=ts_omit_logtail -trimpath \
    -javapkg=io.github.geniusjunp.tailwatch \
    -o "$ANDROID_DIR/app/libs/tsbridge.aar" ./tsbridge
)

echo "Building release APK (with Lint)..."
(cd "$ANDROID_DIR" && ./gradlew assembleRelease lintRelease)
ls -lh "$ANDROID_DIR/app/build/outputs/apk/release/app-release.apk"
echo "Signed with the debug keystore (~/.android/debug.keystore): for sideloading, not for distribution."
