#!/usr/bin/env bash
# Installs the freshly built app and extension for trying them on the
# Windows host, from WSL: closes the development copy of Sona if it is
# running, copies bin/sona.exe over it and starts it again, and copies the
# extension to its unpacked folder. Run through `make dev-install`.
#
# Only the copy in %LOCALAPPDATA%\sona-dev is touched; an installed Sona
# (Programs\Sona) is left alone.
set -euo pipefail

appdata=$(cmd.exe /c 'echo %LOCALAPPDATA%' 2>/dev/null | tr -d '\r')
dir=$(wslpath "$appdata")/sona-dev
exe_win="$appdata\\sona-dev\\sona.exe"
mkdir -p "$dir"

# Close the running copy the way its window's close button does, so it
# saves its settings, and wait for it to exit.
ps() { powershell.exe -NoProfile -NonInteractive -Command "$1" | tr -d '\r'; }
running="Get-Process sona -ErrorAction SilentlyContinue | Where-Object { \$_.Path -eq '$exe_win' }"
if [[ -n $(ps "$running") ]]; then
	echo "Closing the running Sona..."
	ps "$running | ForEach-Object { [void]\$_.CloseMainWindow() }" >/dev/null
	for _ in $(seq 50); do
		[[ -z $(ps "$running") ]] && break
		sleep 0.2
	done
	if [[ -n $(ps "$running") ]]; then
		echo "Sona didn't close. Quit it from its window and run this again." >&2
		exit 1
	fi
fi

cp bin/sona.exe "$dir/sona.exe"
echo "Installed $exe_win"

rm -rf "$dir/extension" && mkdir -p "$dir/extension" && cp -r browser/chromium/. "$dir/extension/"
echo "Copied the extension to $appdata\\sona-dev\\extension"

# Start it detached from this shell.
(cd "$dir" && cmd.exe /c start "" sona.exe >/dev/null 2>&1)
echo "Started Sona. Reload the extension in the browser (Extensions page, reload icon on Sona)."
