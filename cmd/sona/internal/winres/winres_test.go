package winres

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
	"unicode/utf16"
)

func testImages() []image.Image {
	var out []image.Image
	for _, s := range []int{16, 48, 256} {
		img := image.NewNRGBA(image.Rect(0, 0, s, s))
		for i := range img.Pix {
			img.Pix[i] = 0x80
		}
		img.SetNRGBA(0, 0, color.NRGBA{}) // one transparent pixel
		out = append(out, img)
	}
	return out
}

// TestObject parses the object with debug/pe and walks its resource tree
// the way Windows does once the linker has relocated it.
func TestObject(t *testing.T) {
	for _, arch := range []Arch{"amd64", "arm64"} {
		obj, err := Object(arch, testImages(), Version{Major: 1, Minor: 2, Patch: 3, Text: "v1.2.3", Description: "Sona"})
		if err != nil {
			t.Fatal(err)
		}
		f, err := pe.NewFile(bytes.NewReader(obj))
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		if len(f.Sections) != 1 || f.Sections[0].Name != ".rsrc" {
			t.Fatalf("%s: sections %v", arch, f.Sections)
		}
		sec := f.Sections[0]
		data, err := sec.Data()
		if err != nil {
			t.Fatal(err)
		}
		// 3 icons, a group and a version resource: one relocation each.
		if len(sec.Relocs) != 5 {
			t.Errorf("%s: %d relocations, want 5", arch, len(sec.Relocs))
		}
		if len(f.Symbols) != 1 || f.Symbols[0].Name != ".rsrc" || f.Symbols[0].SectionNumber != 1 {
			t.Errorf("%s: symbols %+v", arch, f.Symbols)
		}

		group := lookup(t, data, rtGroupIcon, 1)
		if n := binary.LittleEndian.Uint16(group[4:]); n != 3 {
			t.Errorf("icon group has %d images, want 3", n)
		}
		if w := group[6+2*14]; w != 0 {
			t.Errorf("256-pixel entry has width byte %d, want 0", w)
		}
		if png := lookup(t, data, rtIcon, 3); !bytes.HasPrefix(png, []byte("\x89PNG")) {
			t.Error("256-pixel image is not PNG")
		}
		dib := lookup(t, data, rtIcon, 1)
		if h := binary.LittleEndian.Uint32(dib[8:]); h != 32 {
			t.Errorf("16-pixel DIB height %d, want 32 (image and mask)", h)
		}
		if want := 40 + 16*16*4 + 16*4; len(dib) != want {
			t.Errorf("16-pixel DIB is %d bytes, want %d", len(dib), want)
		}

		ver := lookup(t, data, rtVersion, 1)
		if l := binary.LittleEndian.Uint16(ver); int(l) != len(ver) {
			t.Errorf("version wLength %d, resource is %d bytes", l, len(ver))
		}
		for _, s := range []string{"VS_VERSION_INFO", "FileDescription", "Sona", "v1.2.3", "Translation"} {
			if !bytes.Contains(ver, utf16le(s)) {
				t.Errorf("version resource lacks %q", s)
			}
		}
		// File version 1.2.3.0 in VS_FIXEDFILEINFO, after the 6-byte
		// header and the padded key.
		fixed := ver[6+len(utf16le("VS_VERSION_INFO"))+2+2:]
		if binary.LittleEndian.Uint32(fixed) != 0xfeef04bd {
			t.Fatalf("VS_FIXEDFILEINFO signature not found where expected")
		}
		if ms, ls := binary.LittleEndian.Uint32(fixed[8:]), binary.LittleEndian.Uint32(fixed[12:]); ms != 1<<16|2 || ls != 3<<16 {
			t.Errorf("file version words %#x %#x, want 1.2.3.0", ms, ls)
		}
	}
}

func TestObjectRejectsBadInput(t *testing.T) {
	if _, err := Object("386", testImages(), Version{}); err == nil {
		t.Error("unsupported architecture accepted")
	}
	if _, err := Object("amd64", []image.Image{image.NewNRGBA(image.Rect(0, 0, 16, 8))}, Version{}); err == nil {
		t.Error("non-square icon accepted")
	}
}

// lookup follows type → ID → first language to a resource's data. The
// data entry holds an offset within the section; the linker turns it into
// an address by adding the section's, which is what the relocation is for.
func lookup(t *testing.T, sec []byte, typ, id uint16) []byte {
	t.Helper()
	find := func(dir uint32, want uint16, any bool) uint32 {
		n := binary.LittleEndian.Uint16(sec[dir+14:])
		for i := uint32(0); i < uint32(n); i++ {
			e := dir + 16 + 8*i
			if any || binary.LittleEndian.Uint32(sec[e:]) == uint32(want) {
				return binary.LittleEndian.Uint32(sec[e+4:])
			}
		}
		t.Fatalf("resource %d/%d not found", typ, id)
		return 0
	}
	idDir := find(0, typ, false) &^ 0x80000000
	langDir := find(idDir, id, false) &^ 0x80000000
	entry := find(langDir, 0, true)
	off := binary.LittleEndian.Uint32(sec[entry:])
	size := binary.LittleEndian.Uint32(sec[entry+4:])
	return sec[off : off+size]
}

func utf16le(s string) []byte {
	var b []byte
	for _, c := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

// TestICO reads an .ico file back: its directory must point at each image,
// the 256-pixel one stored as PNG and the others as DIBs.
func TestICO(t *testing.T) {
	images := testImages()
	ico, err := ICO(images)
	if err != nil {
		t.Fatal(err)
	}
	if typ, n := binary.LittleEndian.Uint16(ico[2:]), binary.LittleEndian.Uint16(ico[4:]); typ != 1 || int(n) != len(images) {
		t.Fatalf("ICONDIR type %d count %d, want 1 and %d", typ, n, len(images))
	}
	end := 6 + 16*len(images)
	for i, img := range images {
		e := ico[6+16*i:]
		size := img.Bounds().Dx()
		if w := int(e[0]); w != size%256 {
			t.Errorf("image %d: width byte %d, want %d", i, w, size%256)
		}
		n, off := binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
		if int(off) != end {
			t.Errorf("image %d at offset %d, want %d (right after the previous one)", i, off, end)
		}
		end = int(off + n)
		if end > len(ico) {
			t.Fatalf("image %d runs past the end of the file", i)
		}
		data := ico[off:end]
		if size == 256 {
			if _, err := png.Decode(bytes.NewReader(data)); err != nil {
				t.Errorf("256-pixel image isn't a PNG: %v", err)
			}
		} else if h := int32(binary.LittleEndian.Uint32(data[8:])); binary.LittleEndian.Uint32(data) != 40 || h != int32(2*size) {
			t.Errorf("image %d: not a DIB of height %d (color and mask)", i, 2*size)
		}
	}
	if end != len(ico) {
		t.Errorf("%d bytes after the last image", len(ico)-end)
	}
	if _, err := ICO(nil); err == nil {
		t.Error("icon without images accepted")
	}
	if _, err := ICO([]image.Image{image.NewNRGBA(image.Rect(0, 0, 300, 300))}); err == nil {
		t.Error("image larger than 256 pixels accepted")
	}
}
