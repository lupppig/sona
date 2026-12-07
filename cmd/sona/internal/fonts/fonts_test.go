package fonts

import (
	"image"
	"testing"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/widget"
)

// TestCollection checks every face parses and that the shaper picks the
// right family: mono text is wider than the same proportional text.
func TestCollection(t *testing.T) {
	faces, err := Collection()
	if err != nil {
		t.Fatal(err)
	}
	if len(faces) != 6 {
		t.Fatalf("%d faces, want 6", len(faces))
	}
	shaper := text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
	width := func(tf font.Typeface) int {
		gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(1000, 100))}
		gtx.Constraints.Min.X = 0
		l := widget.Label{MaxLines: 1}
		return l.Layout(gtx, shaper, font.Font{Typeface: tf}, 20, "iiiiiiii", op.CallOp{}).Size.X
	}
	sans, mono := width(Sans), width(Mono)
	if sans == 0 || mono <= sans {
		t.Errorf("width of iiiiiiii: sans %d, mono %d; want mono wider", sans, mono)
	}
}
