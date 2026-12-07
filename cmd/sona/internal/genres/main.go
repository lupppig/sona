// Command genres writes the app's Windows resources, its icon and version
// information, as rsrc_windows_amd64.syso and rsrc_windows_arm64.syso,
// which go build links into sona.exe. make app and make dist run it; the
// files are build outputs and not committed.
//
//	go run ./internal/genres -version v0.1.0 [-out .] [-png logo.png] [-ico sona.ico]
package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/lupppig/sona/cmd/sona/internal/logo"
	"github.com/lupppig/sona/cmd/sona/internal/winres"
)

// iconSizes are the sizes Windows picks from for the title bar, taskbar,
// Alt+Tab and Explorer at common display scales.
var iconSizes = []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}

func main() {
	version := flag.String("version", "dev", "version `text`, such as v0.1.0; its leading numbers become the file version")
	out := flag.String("out", ".", "output `directory` for the .syso files")
	pngPath := flag.String("png", "", "also write the logo at 256 pixels to this PNG `file`")
	icoPath := flag.String("ico", "", "also write the icon to this .ico `file`, for the installer")
	flag.Parse()
	log.SetFlags(0)

	var images []image.Image
	for _, s := range iconSizes {
		images = append(images, logo.Draw(s))
	}
	v := winres.Version{
		Text:        *version,
		Description: "Sona",
		ProductName: "Sona",
		Copyright:   "Copyright (c) 2026 lupppig. MIT License.",
		Filename:    "sona.exe",
	}
	v.Major, v.Minor, v.Patch = numericVersion(*version)
	for _, arch := range []winres.Arch{"amd64", "arm64"} {
		obj, err := winres.Object(arch, images, v)
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(*out, fmt.Sprintf("rsrc_windows_%s.syso", arch)), obj, 0o644); err != nil {
			log.Fatal(err)
		}
	}
	if *icoPath != "" {
		ico, err := winres.ICO(images)
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(*icoPath, ico, 0o644); err != nil {
			log.Fatal(err)
		}
	}
	if *pngPath != "" {
		f, err := os.Create(*pngPath)
		if err != nil {
			log.Fatal(err)
		}
		if err := png.Encode(f, images[len(images)-1]); err != nil {
			log.Fatal(err)
		}
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
	}
}

var versionNumbers = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// numericVersion extracts major, minor and patch from a version such as
// v0.1.0 or v0.1.0-3-gabc1234. Other text, such as a bare commit hash,
// gives 0.0.0.
func numericVersion(s string) (major, minor, patch uint16) {
	m := versionNumbers.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, 0
	}
	n := func(s string) uint16 {
		v, err := strconv.ParseUint(s, 10, 16)
		if err != nil {
			return 0
		}
		return uint16(v)
	}
	return n(m[1]), n(m[2]), n(m[3])
}
