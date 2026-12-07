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

ps() { powershell.exe -NoProfile -NonInteractive -Command "$1" | tr -d '\r'; }
procs="Get-CimInstance Win32_Process -Filter \"Name='sona.exe'\" | Where-Object { \$_.ExecutablePath -eq '$exe_win' }"

# Browser hosts are the same executable, started by a browser for its
# extension. They have no window and keep no state; the extension
# reconnects. Stop them so the file can be replaced.
hosts="$procs | Where-Object { \$_.CommandLine -match 'chrome-extension://' }"
if [[ -n $(ps "$hosts") ]]; then
	echo "Stopping the browser host..."
	ps "$hosts | ForEach-Object { Stop-Process -Id \$_.ProcessId -Force }" >/dev/null
fi

# Close the app the way its window's close button does, so it saves its
# settings, and wait for it and any host to exit.
if [[ -n $(ps "$procs") ]]; then
	echo "Closing the running Sona..."
	ps "$procs | ForEach-Object { [void](Get-Process -Id \$_.ProcessId).CloseMainWindow() }" >/dev/null
fi
for _ in $(seq 50); do
	[[ -z $(ps "$procs") ]] && break
	sleep 0.2
done
if [[ -n $(ps "$procs") ]]; then
	echo "Sona didn't close. Quit it from its window and run this again." >&2
	exit 1
fi

cp bin/sona.exe "$dir/sona.exe"
echo "Installed $exe_win"

rm -rf "$dir/extension" && mkdir -p "$dir/extension" && cp -r browser/chromium/. "$dir/extension/"
echo "Copied the extension to $appdata\\sona-dev\\extension"

# Start it detached: a process started through cmd.exe would keep this
# shell's output open until Sona exits.
ps "Start-Process -FilePath '$exe_win' -WorkingDirectory '$appdata\\sona-dev'" >/dev/null
echo "Started Sona. Reload the extension in the browser (Extensions page, reload icon on Sona)."
