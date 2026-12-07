#!/bin/sh
# Builds a package's tests for Windows and runs them on the Windows host.
# Intended for development under WSL, where Windows executables can be
# launched directly. Hardware tests are enabled (SONA_HW_TEST=1) and may
# briefly play a quiet tone on the default output device.
#
# Usage: scripts/wintest.sh ./platform/wasapi [-test.run Pattern] [-test.v]
#        scripts/wintest.sh ./cmd/sona -test.v   (the app, a separate module)
set -eu

pkg=${1:?usage: $0 <package> [test flags]}
shift

if [ -z "${SONA_WIN_DIR:-}" ]; then
	appdata=$(cmd.exe /c 'echo %LOCALAPPDATA%' 2>/dev/null | tr -d '\r')
	SONA_WIN_DIR=$(wslpath "$appdata")/sona-dev
fi
mkdir -p "$SONA_WIN_DIR"

# Windows can't reliably run executables from \\wsl$ paths, so the test
# binary is built into a Windows directory and run from there.
bin="$SONA_WIN_DIR/$(basename "$pkg").test.exe"
# Built from inside the package so that nested modules (cmd/sona) work too.
(cd "$pkg" && GOOS=windows go test -c -o "$bin" .)
cd "$SONA_WIN_DIR"
# WSLENV lists the variables passed through to Windows processes.
SONA_HW_TEST=1 WSLENV="SONA_HW_TEST:SONA_HW_HOTPLUG:SONA_UI_SNAPSHOTS${WSLENV:+:$WSLENV}" "./$(basename "$bin")" "$@"
