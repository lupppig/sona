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
   `sona-v0.1.0-windows-amd64.exe` and `-arm64.exe` with `make dist`, and
   creates a **draft** GitHub release with them, `SHA256SUMS` and the
   changelog section. It fails if the changelog has no section for the tag.
6. Download the amd64 executable from the draft, check it starts and shows
   the version under Settings > Diagnostics, then publish the draft.

`make dist VERSION=v0.1.0` builds the same files locally into `dist/`.

## Not done yet

- **Code signing.** The executables are unsigned, so Windows SmartScreen
  warns on first run until they gain reputation. Signing needs a
  certificate (for example Azure Trusted Signing or an OV code-signing
  certificate) and a signing step in the workflow.
- **Icon and version resource.** The executable has no icon or Windows
  version information yet; the window uses the default icon.
- **Installer.** Releases are standalone executables. Sona keeps its
  settings in `%APPDATA%\Sona` and its log in `%LOCALAPPDATA%\Sona`; to
  remove it, delete the executable and those folders, and turn off "Start
  with Windows" first (it is a value under
  `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`).
- **License.** The repository has no license file yet. Choose one before
  the first public release.
