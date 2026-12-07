//go:build !(windows && (amd64 || arm64))

// Command sona is the Sona desktop application. It currently runs on
// 64-bit Windows only; see main_windows.go.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "the Sona app currently needs 64-bit Windows")
	os.Exit(1)
}
