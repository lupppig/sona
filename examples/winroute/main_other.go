//go:build !(windows && (amd64 || arm64))

// Command winroute is Windows-only; see main_windows.go.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "winroute needs 64-bit Windows")
	os.Exit(1)
}
