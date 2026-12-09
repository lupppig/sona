#!/usr/bin/env bash
# Builds the Android spike, installs it on the phone connected to the
# Windows host, starts it and its helper as the shell user, then shows
# their log. From WSL; run through
# `make android-spike`.
#
# Needs a JDK 17 (JAVA_HOME, or one in ~/.local/jdk), the Android SDK
# (ANDROID_HOME, or ~/Android/Sdk), and Windows platform-tools in
# %LOCALAPPDATA%\sona-dev\android-sdk, where adb.exe can reach USB.
set -euo pipefail

export JAVA_HOME=${JAVA_HOME:-$(ls -d ~/.local/jdk/* 2>/dev/null | head -1)}
sdk=${ANDROID_HOME:-$HOME/Android/Sdk}
appdata=$(cmd.exe /c 'echo %LOCALAPPDATA%' 2>/dev/null | tr -d '\r')
adb="$(wslpath "$appdata")/sona-dev/android-sdk/platform-tools/adb.exe"
[[ -x $adb ]] || { echo "No $adb; see android/spike/README.md." >&2; exit 1; }

cd android
[[ -f local.properties ]] || echo "sdk.dir=$sdk" > local.properties
./gradlew -q :spike:assembleDebug

if ! "$adb" devices | tr -d '\r' | grep -q $'\tdevice$'; then
	echo "No phone connected: plug it in by USB with USB debugging on, and allow this computer." >&2
	exit 1
fi
# adb.exe fails to stream an APK from a WSL path (\\wsl.localhost\...),
# so install a copy in a Windows folder.
cp spike/build/outputs/apk/debug/spike-debug.apk "$(wslpath "$appdata")/sona-dev/sona-spike.apk"
"$adb" install -r "$appdata\\sona-dev\\sona-spike.apk" | tr -d '\r'
"$adb" logcat -c
"$adb" shell am start -n com.sona.spike/.MainActivity | tr -d '\r'

# Start the helper as the shell user, from the app's own APK, replacing a
# running one; this is SonaRouter.helperCommand. setsid and nohup keep it
# running after adb disconnects; without its own stdin, adb would wait
# for it.
# Stopping it is a call of its own: pkill -f would match a shell whose
# command line also starts the helper, and kill it.
"$adb" shell 'pkill -f "[i]o.github.lupppig.sona.helper.HelperMain"' || true
"$adb" shell 'CLASSPATH=$(pm path com.sona.spike | head -n 1 | cut -d: -f2) setsid nohup app_process /system/bin io.github.lupppig.sona.helper.HelperMain com.sona.spike </dev/null >/dev/null 2>&1 &' | tr -d '\r'

echo "Showing the spike's and the library's log; Ctrl+C to stop."
exec "$adb" logcat -s SonaSpike:V Sona:V SonaHelper:V AndroidRuntime:E
