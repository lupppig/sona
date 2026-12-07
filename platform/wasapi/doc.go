// Package wasapi connects a sona.Engine to Windows audio devices through
// the Windows Audio Session API (WASAPI).
//
// It is implemented in pure Go (COM calls through package syscall), so it
// needs no C toolchain. It supports 64-bit Windows 10 and 11 (amd64 and
// arm64); on other platforms the package is empty.
//
// See docs/PLATFORM_SUPPORT.md for which capabilities are implemented and
// how they were verified.
package wasapi
