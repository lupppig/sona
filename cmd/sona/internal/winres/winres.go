// Package winres writes Windows resources (an application icon and version
// information) as a COFF object file. Saved as a .syso file in a main
// package's directory, it is linked into the executable by go build; the
// window, taskbar and Explorer then show the icon, and Windows shows the
// version information's description as the application's name, for
// example in the volume mixer.
//
// Only what Sona needs is implemented: one icon group (resource ID 1, which
// Gio uses for the window) and one version resource.
package winres

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"slices"
	"unicode/utf16"
)

// Resource types and the language every resource is stored under
// (English, United States, as resource tools conventionally use).
const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16
	langEnUS    = 0x0409
)

// Version is the content of the version resource.
type Version struct {
	// Major, Minor and Patch form the numeric file and product version.
	Major, Minor, Patch uint16
	// Text is the version as shown, which may be more than the numbers,
	// for example "v0.1.0" or "v0.1.0-3-gabc1234".
	Text        string
	Description string // shown by Windows as the application's name
	ProductName string
	Copyright   string
	Filename    string // the executable's original file name
}

// Arch is a target architecture: "amd64" or "arm64".
type Arch string

// Object returns a COFF object for arch containing an icon made of images
// (square, one per size, at most 256 pixels) and the version resource.
func Object(arch Arch, images []image.Image, v Version) ([]byte, error) {
	var machine, reloc uint16
	switch arch {
	case "amd64":
		machine, reloc = 0x8664, 3 // IMAGE_FILE_MACHINE_AMD64, IMAGE_REL_AMD64_ADDR32NB
	case "arm64":
		machine, reloc = 0xaa64, 2 // IMAGE_FILE_MACHINE_ARM64, IMAGE_REL_ARM64_ADDR32NB
	default:
		return nil, fmt.Errorf("winres: unsupported architecture %q", arch)
	}

	data, err := iconImages(images)
	if err != nil {
		return nil, err
	}
	var res []resource
	group := new(bytes.Buffer)
	put(group, uint16(0), uint16(1), uint16(len(images))) // ICONDIR: reserved, type icon, count
	for i, d := range data {
		id := uint16(i + 1)
		res = append(res, resource{typ: rtIcon, id: id, data: d})
		dim := uint8(images[i].Bounds().Dx() % 256) // 0 means 256
		// GRPICONDIRENTRY: width, height, colors, reserved, planes,
		// bit count, size, resource ID.
		put(group, dim, dim, uint8(0), uint8(0), uint16(1), uint16(32), uint32(len(d)), id)
	}
	res = append(res,
		resource{typ: rtGroupIcon, id: 1, data: group.Bytes()},
		resource{typ: rtVersion, id: 1, data: versionInfo(v)},
	)
	section, relocs := resourceSection(res)
	return coffObject(machine, reloc, section, relocs), nil
}

// ICO returns an .ico file of images (square, one per size, at most 256
// pixels), for places that take an icon file rather than an executable,
// such as an installer's entry in Windows' list of installed apps.
func ICO(images []image.Image) ([]byte, error) {
	data, err := iconImages(images)
	if err != nil {
		return nil, err
	}
	b := new(bytes.Buffer)
	put(b, uint16(0), uint16(1), uint16(len(images))) // ICONDIR: reserved, type icon, count
	offset := 6 + 16*len(images)
	for i, d := range data {
		dim := uint8(images[i].Bounds().Dx() % 256) // 0 means 256
		// ICONDIRENTRY: width, height, colors, reserved, planes, bit
		// count, size, offset of the image in the file.
		put(b, dim, dim, uint8(0), uint8(0), uint16(1), uint16(32), uint32(len(d)), uint32(offset))
		offset += len(d)
	}
	for _, d := range data {
		b.Write(d)
	}
	return b.Bytes(), nil
}

// iconImages checks and encodes each image of an icon.
func iconImages(images []image.Image) ([][]byte, error) {
	if len(images) == 0 {
		return nil, errors.New("winres: an icon needs at least one image")
	}
	var data [][]byte
	for _, img := range images {
		size := img.Bounds().Dx()
		if size != img.Bounds().Dy() || size < 1 || size > 256 {
			return nil, fmt.Errorf("winres: icon image %v is not a square of at most 256 pixels", img.Bounds())
		}
		d, err := iconImage(img)
		if err != nil {
			return nil, err
		}
		data = append(data, d)
	}
	return data, nil
}

type resource struct {
	typ, id uint16
	data    []byte
}

// iconImage encodes one icon image. 256-pixel images are stored as PNG,
// as Windows expects; smaller ones as 32-bit DIBs, which every part of
// Windows can read.
func iconImage(img image.Image) ([]byte, error) {
	size := img.Bounds().Dx()
	if size == 256 {
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	}
	maskStride := (size + 31) / 32 * 4
	b := new(bytes.Buffer)
	// BITMAPINFOHEADER; the height covers the color image and the mask.
	put(b, uint32(40), int32(size), int32(2*size), uint16(1), uint16(32), uint32(0),
		uint32(size*size*4+size*maskStride), int32(0), int32(0), uint32(0), uint32(0))
	mask := make([]byte, size*maskStride)
	origin := img.Bounds().Min
	for y := size - 1; y >= 0; y-- { // bottom-up
		for x := 0; x < size; x++ {
			r, g, bl, a := img.At(origin.X+x, origin.Y+y).RGBA()
			// RGBA is premultiplied; DIB icons are not.
			if a > 0 {
				r, g, bl = r*0xffff/a, g*0xffff/a, bl*0xffff/a
			}
			b.Write([]byte{byte(bl >> 8), byte(g >> 8), byte(r >> 8), byte(a >> 8)})
			if a == 0 {
				row := size - 1 - y
				mask[row*maskStride+x/8] |= 0x80 >> (x % 8)
			}
		}
	}
	b.Write(mask)
	return b.Bytes(), nil
}

// versionInfo encodes a VS_VERSIONINFO resource.
func versionInfo(v Version) []byte {
	ms := uint32(v.Major)<<16 | uint32(v.Minor)
	ls := uint32(v.Patch) << 16
	fixed := new(bytes.Buffer)
	// VS_FIXEDFILEINFO: signature, structure version, file version,
	// product version, flags mask, flags, OS (VOS_NT_WINDOWS32), type
	// (VFT_APP), subtype, date.
	put(fixed, uint32(0xfeef04bd), uint32(0x00010000), ms, ls, ms, ls,
		uint32(0x3f), uint32(0), uint32(0x00040004), uint32(1), uint32(0), uint32(0), uint32(0))

	var strs []*block
	for _, kv := range [][2]string{
		{"CompanyName", ""},
		{"FileDescription", v.Description},
		{"FileVersion", v.Text},
		{"InternalName", v.ProductName},
		{"LegalCopyright", v.Copyright},
		{"OriginalFilename", v.Filename},
		{"ProductName", v.ProductName},
		{"ProductVersion", v.Text},
	} {
		if kv[1] != "" {
			strs = append(strs, &block{key: kv[0], text: kv[1]})
		}
	}
	root := &block{key: "VS_VERSION_INFO", binary: fixed.Bytes(), children: []*block{
		{key: "StringFileInfo", children: []*block{{key: "040904b0", children: strs}}},
		{key: "VarFileInfo", children: []*block{
			// Language 0x0409 with code page 1200 (UTF-16).
			{key: "Translation", binary: []byte{0x09, 0x04, 0xb0, 0x04}},
		}},
	}}
	return root.encode()
}

// block is a node of a version resource: a key, an optional binary or
// text value, and children.
type block struct {
	key      string
	binary   []byte
	text     string
	children []*block
}

// encode writes the block: wLength, wValueLength, wType, the key, the
// value and the children, each 32-bit aligned. wLength excludes padding
// after the block.
func (b *block) encode() []byte {
	var value []byte
	var valueLen, typ uint16
	switch {
	case b.text != "":
		value = utf16z(b.text)
		valueLen, typ = uint16(len(value)/2), 1 // in characters, with the terminator
	case b.binary != nil:
		value, valueLen = b.binary, uint16(len(b.binary))
	default:
		typ = 1
	}
	out := new(bytes.Buffer)
	put(out, uint16(0), valueLen, typ)
	out.Write(utf16z(b.key))
	pad4(out)
	out.Write(value)
	for _, c := range b.children {
		pad4(out)
		out.Write(c.encode())
	}
	data := out.Bytes()
	binary.LittleEndian.PutUint16(data, uint16(len(data)))
	return data
}

// resourceSection lays out the resource directory tree (type, then ID,
// then language) followed by the data. It returns the section and the
// offsets of the data entries' address fields, which need relocating to
// the section's address in the executable.
func resourceSection(res []resource) ([]byte, []uint32) {
	slices.SortFunc(res, func(a, b resource) int {
		if a.typ != b.typ {
			return int(a.typ) - int(b.typ)
		}
		return int(a.id) - int(b.id)
	})
	var types []uint16
	byType := map[uint16][]resource{}
	for _, r := range res {
		if len(byType[r.typ]) == 0 {
			types = append(types, r.typ)
		}
		byType[r.typ] = append(byType[r.typ], r)
	}

	const dirSize, entrySize, dataEntrySize = 16, 8, 16
	// Sizes of the three directory levels, then the data entries.
	root := dirSize + entrySize*len(types)
	idDirs := 0
	for _, t := range types {
		idDirs += dirSize + entrySize*len(byType[t])
	}
	langDirs := len(res) * (dirSize + entrySize)
	dataEntries := align8(root + idDirs + langDirs)
	dataStart := dataEntries + dataEntrySize*len(res)

	section := make([]byte, dataStart)
	var relocs []uint32
	dir := func(at, n int) int {
		binary.LittleEndian.PutUint16(section[at+14:], uint16(n)) // ID entries
		return at + dirSize
	}
	entry := func(at int, id uint16, target int, subdir bool) {
		binary.LittleEndian.PutUint32(section[at:], uint32(id))
		t := uint32(target)
		if subdir {
			t |= 0x80000000
		}
		binary.LittleEndian.PutUint32(section[at+4:], t)
	}

	nextID := root
	nextLang := root + idDirs
	nextData := dataEntries
	at := dir(0, len(types))
	for _, t := range types {
		entry(at, t, nextID, true)
		at += entrySize
		idAt := dir(nextID, len(byType[t]))
		nextID = idAt + entrySize*len(byType[t])
		for _, r := range byType[t] {
			entry(idAt, r.id, nextLang, true)
			idAt += entrySize
			langAt := dir(nextLang, 1)
			nextLang = langAt + entrySize
			entry(langAt, langEnUS, nextData, false)

			// IMAGE_RESOURCE_DATA_ENTRY: address (relative to the
			// section until relocated), size, code page, reserved.
			off := align8(len(section))
			section = append(section, make([]byte, off-len(section))...)
			binary.LittleEndian.PutUint32(section[nextData:], uint32(off))
			binary.LittleEndian.PutUint32(section[nextData+4:], uint32(len(r.data)))
			relocs = append(relocs, uint32(nextData))
			nextData += dataEntrySize
			section = append(section, r.data...)
		}
	}
	section = append(section, make([]byte, align8(len(section))-len(section))...)
	return section, relocs
}

// coffObject wraps a .rsrc section in a COFF object file with one section
// symbol, which the relocations refer to.
func coffObject(machine, relocType uint16, section []byte, relocs []uint32) []byte {
	const fileHeader, sectionHeader, relocSize = 20, 40, 10
	rawAt := fileHeader + sectionHeader
	relocAt := rawAt + len(section)
	symAt := relocAt + relocSize*len(relocs)

	b := new(bytes.Buffer)
	// IMAGE_FILE_HEADER: machine, sections, timestamp, symbol table,
	// symbols, optional header size, characteristics.
	put(b, machine, uint16(1), uint32(0), uint32(symAt), uint32(1), uint16(0), uint16(0))
	// IMAGE_SECTION_HEADER for .rsrc: initialized, readable data.
	b.WriteString(".rsrc\x00\x00\x00")
	put(b, uint32(0), uint32(0), uint32(len(section)), uint32(rawAt), uint32(relocAt), uint32(0),
		uint16(len(relocs)), uint16(0), uint32(0x40000040))
	b.Write(section)
	for _, r := range relocs {
		put(b, r, uint32(0), relocType) // offset, symbol 0, type
	}
	// The section symbol: name, value, section 1, type, IMAGE_SYM_CLASS_STATIC,
	// no auxiliary records. Then an empty string table.
	b.WriteString(".rsrc\x00\x00\x00")
	put(b, uint32(0), int16(1), uint16(0), uint8(3), uint8(0))
	put(b, uint32(4))
	return b.Bytes()
}

func put(b *bytes.Buffer, vs ...any) {
	for _, v := range vs {
		binary.Write(b, binary.LittleEndian, v) // fixed-size values only; cannot fail
	}
}

func utf16z(s string) []byte {
	u := append(utf16.Encode([]rune(s)), 0)
	out := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(out[2*i:], c)
	}
	return out
}

func pad4(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}

func align8(n int) int { return (n + 7) &^ 7 }
