#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
BUILD="$ROOT/build"
DIST="$ROOT/dist"
SDK="${ANDROID_SDK_ROOT:-${ANDROID_HOME:-/usr/lib/android-sdk}}"
BUILD_TOOLS="${BUILD_TOOLS:-$SDK/build-tools/34.0.0}"
PLATFORM_JAR="${ANDROID_JAR:-$SDK/platforms/android-34/android.jar}"
AAPT2="$BUILD_TOOLS/aapt2"
D8="$BUILD_TOOLS/d8"
R8_JAR="${R8_JAR:-}"
if [ -z "$R8_JAR" ]; then
  if [ -f "$SDK/cmdline-tools/latest/lib/r8.jar" ]; then
    R8_JAR="$SDK/cmdline-tools/latest/lib/r8.jar"
  else
    R8_JAR="$(find "$SDK/cmdline-tools" -type f -path "*/lib/r8.jar" 2>/dev/null | sort -V | tail -1)"
  fi
fi
ZIPALIGN="$BUILD_TOOLS/zipalign"
APKSIGNER="$BUILD_TOOLS/apksigner"
APK="$DIST/OpenWebKTV-TV.apk"

for f in "$AAPT2" "$D8" "$ZIPALIGN" "$APKSIGNER" "$PLATFORM_JAR"; do
  [ -e "$f" ] || { echo "缺少 Android SDK 文件: $f" >&2; exit 1; }
done

rm -rf "$BUILD"
mkdir -p "$BUILD/gen" "$BUILD/classes" "$BUILD/dex" "$DIST"

"$AAPT2" compile --dir "$ROOT/res" -o "$BUILD/res.zip"
"$AAPT2" link -o "$BUILD/resources.apk" -I "$PLATFORM_JAR" \
  --manifest "$ROOT/AndroidManifest.xml" \
  --min-sdk-version 23 --target-sdk-version 34 \
  --version-code 1 --version-name 1.0 \
  --java "$BUILD/gen" "$BUILD/res.zip"

find "$ROOT/src" "$BUILD/gen" -name "*.java" > "$BUILD/sources.txt"
javac -encoding UTF-8 -source 8 -target 8 -Xlint:-options -XDstringConcat=inline -bootclasspath "$PLATFORM_JAR" -classpath "$PLATFORM_JAR" -d "$BUILD/classes" @"$BUILD/sources.txt"

find "$BUILD/classes" -name "*.class" > "$BUILD/classes.txt"
if [ -f "$R8_JAR" ]; then
  java -cp "$R8_JAR" com.android.tools.r8.D8 --lib "$PLATFORM_JAR" --min-api 23 --output "$BUILD/dex" $(cat "$BUILD/classes.txt")
else
  "$D8" --lib "$PLATFORM_JAR" --min-api 23 --output "$BUILD/dex" $(cat "$BUILD/classes.txt")
fi

python3 - "$BUILD/resources.apk" "$BUILD/dex/classes.dex" "$BUILD/unaligned.apk" <<"PY"
import shutil, sys, zipfile
src, dex, dst = sys.argv[1:4]
shutil.copyfile(src, dst)
with zipfile.ZipFile(dst, "a", zipfile.ZIP_DEFLATED) as z:
    z.write(dex, "classes.dex")
PY

"$ZIPALIGN" -f 4 "$BUILD/unaligned.apk" "$BUILD/aligned.apk"
KEYSTORE="$ROOT/debug.keystore"
if [ ! -f "$KEYSTORE" ]; then
  keytool -genkeypair -keystore "$KEYSTORE" -storepass android -keypass android \
    -alias androiddebugkey -keyalg RSA -keysize 2048 -validity 10000 \
    -dname "CN=Android Debug,O=Android,C=US" >/dev/null 2>&1
fi
"$APKSIGNER" sign --ks "$KEYSTORE" --ks-key-alias androiddebugkey \
  --ks-pass pass:android --key-pass pass:android --out "$APK" "$BUILD/aligned.apk"
echo "APK: $APK"
"$APKSIGNER" verify --verbose "$APK" | head -5
