# Releasing

The engine module and the desktop app are versioned together, with one
tag per release (`v0.1.0`). Before 1.0.0, a minor version may change the
public API; patch versions don't.

## Steps

1. Run the full checks, including the hardware suites on a Windows
   machine, and try the app with real applications:

   ```sh
   make check wintest winapptest
   ```

2. In `CHANGELOG.md`, rename `[Unreleased]` to the version and date, for
   example `## [0.1.0] - 2027-01-15`. Update the link at the bottom, and
   start a new empty `[Unreleased]` section.
3. Update the status lines in `README.md` and `docs/PLATFORM_SUPPORT.md`
   if they changed.
4. Commit, then tag and push:

   ```sh
   git tag -a v0.1.0 -m "Sona 0.1.0"
   git push origin main v0.1.0
   ```

5. The `release` workflow runs `make check`, builds
   `sona-v0.1.0-windows-amd64.exe` and `-arm64.exe` and the installer
   `sona-v0.1.0-windows-amd64.msi` with `make dist`, and creates a
   **draft** GitHub release with them, `SHA256SUMS` and the changelog
   section. It fails if the changelog has no section for the tag.
6. Download the installer from the draft and install it. Check Sona opens,
   shows the version under Settings > Diagnostics, and appears in the Start
   menu and in Settings > Apps > Installed apps. Then publish the draft.

`make dist VERSION=v0.1.0` builds the same files locally into `dist/`. It
needs `wixl`, from msitools (`sudo apt install wixl` on Debian and
Ubuntu).

## The installer

`packaging/windows/sona.wxs` defines a Windows Installer package, built
with [wixl](https://gitlab.gnome.org/GNOME/msitools) rather than the WiX
Toolset: wixl runs on Linux, and WiX 6 and later require accepting a
maintenance-fee licence. The package:

- installs for the current user, without an administrator prompt, into
  `%LOCALAPPDATA%\Programs\Sona`, with a Start menu shortcut, and opens
  Sona after an interactive install;
- replaces an older installed version (a major upgrade; its `UpgradeCode`
  must never change) and refuses to replace a newer one;
- on uninstall, runs `sona.exe -unregister`, which removes start at
  sign-in and the browser extension's registration if they point at the
  installed copy (not at a standalone executable elsewhere). Settings
  (`%APPDATA%\Sona`) and the log (`%LOCALAPPDATA%\Sona`) stay.

Its version is the tag's three numbers. Builds from anything but an exact
release tag are numbered 0.0.0, so they never replace a release.

There is no ARM64 installer: the wixl in current Linux distributions
can't build one. ARM64 users run the standalone executable.

## Not done yet

- **Code signing.** The executables are unsigned, so Windows SmartScreen
  warns on first run until they gain reputation. Signing needs a
  certificate (for example Azure Trusted Signing or an OV code-signing
  certificate) and a signing step in the workflow.
- **ARM64 installer**, once a wixl with ARM64 support is packaged.
- **Standalone executables** keep their settings in `%APPDATA%\Sona` and
  their log in `%LOCALAPPDATA%\Sona`. To remove one, run it with
  `-unregister`, then delete it and those folders.
