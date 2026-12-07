// Package fonts embeds the app's typefaces: IBM Plex Sans for text and IBM
// Plex Mono for labels and figures. They are IBM's static TrueType files,
// unchanged, under the SIL Open Font License (OFL.txt).
package fonts

import (
	_ "embed"
	"fmt"

	"gioui.org/font"
	"gioui.org/font/opentype"
)

// Typefaces to select in font.Font.Typeface.
const (
	Sans font.Typeface = "IBM Plex Sans"
	Mono font.Typeface = "IBM Plex Mono"
)

var (
	//go:embed IBMPlexSans-Regular.ttf
	sansRegular []byte
	//go:embed IBMPlexSans-Medium.ttf
	sansMedium []byte
	//go:embed IBMPlexSans-SemiBold.ttf
	sansSemiBold []byte
	//go:embed IBMPlexSans-Bold.ttf
	sansBold []byte
	//go:embed IBMPlexMono-Regular.ttf
	monoRegular []byte
	//go:embed IBMPlexMono-SemiBold.ttf
	monoSemiBold []byte
)

// Collection returns the faces, for text.NewShaper(text.WithCollection(...)).
func Collection() ([]font.FontFace, error) {
	faces := []struct {
		data   []byte
		family font.Typeface
		weight font.Weight
	}{
		{sansRegular, Sans, font.Normal},
		{sansMedium, Sans, font.Medium},
		{sansSemiBold, Sans, font.SemiBold},
		{sansBold, Sans, font.Bold},
		{monoRegular, Mono, font.Normal},
		{monoSemiBold, Mono, font.SemiBold},
	}
	var out []font.FontFace
	for _, f := range faces {
		face, err := opentype.Parse(f.data)
		if err != nil {
			return nil, fmt.Errorf("fonts: %s %v: %w", f.family, f.weight, err)
		}
		out = append(out, font.FontFace{Font: font.Font{Typeface: f.family, Weight: f.weight}, Face: face})
	}
	return out, nil
}
