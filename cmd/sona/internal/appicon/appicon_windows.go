//go:build windows && (amd64 || arm64)

package appicon

import (
	"fmt"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32               = windows.NewLazySystemDLL("shell32.dll")
	procSHDefExtractIconW = shell32.NewProc("SHDefExtractIconW")

	user32          = windows.NewLazySystemDLL("user32.dll")
	procGetIconInfo = user32.NewProc("GetIconInfo")
	procDestroyIcon = user32.NewProc("DestroyIcon")

	gdi32                  = windows.NewLazySystemDLL("gdi32.dll")
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procDeleteObject       = gdi32.NewProc("DeleteObject")
	procGetObjectW         = gdi32.NewProc("GetObjectW")
	procGetDIBits          = gdi32.NewProc("GetDIBits")
)

const (
	biRGB        = 0
	dibRGBColors = 0
	sFalse       = 1
	maxIconSize  = 256 // the largest size icon files store
)

// iconInfo mirrors ICONINFO.
type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  windows.Handle
	hbmColor windows.Handle
}

// bitmap mirrors BITMAP.
type bitmap struct {
	bmType       int32
	bmWidth      int32
	bmHeight     int32
	bmWidthBytes int32
	bmPlanes     uint16
	bmBitsPixel  uint16
	bmBits       uintptr
}

// bitmapInfo mirrors BITMAPINFO with room for a 256-entry color table,
// which GetDIBits may write for some formats even when 32-bit pixels are
// asked for.
type bitmapInfo struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
	colors          [256]uint32
}

// Load returns the icon of the executable exe at size by size pixels, the
// size Windows shows it at when asked for that size: the closest size the
// file stores, scaled if needed. size must be between 1 and 256.
//
// It uses the file's first icon, as Explorer does. An executable without
// an icon, or a file that can't be read, is an error.
func Load(exe string, size int) (image.Image, error) {
	if size < 1 || size > maxIconSize {
		return nil, fmt.Errorf("appicon: size %d out of range [1, %d]", size, maxIconSize)
	}
	path, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, err
	}
	var icon windows.Handle
	// The size's low word is the large icon's; no small icon is asked for.
	hr, _, _ := procSHDefExtractIconW.Call(uintptr(unsafe.Pointer(path)), 0, 0,
		uintptr(unsafe.Pointer(&icon)), 0, uintptr(size))
	switch {
	case int32(hr) < 0:
		return nil, fmt.Errorf("appicon: extracting the icon of %s: %w (0x%08X)", exe, windows.Errno(hr), uint32(hr))
	case hr == sFalse || icon == 0:
		return nil, fmt.Errorf("appicon: %s has no icon", exe)
	}
	defer procDestroyIcon.Call(uintptr(icon))
	return iconImage(icon)
}

// iconImage reads the pixels of icon.
func iconImage(icon windows.Handle) (*image.NRGBA, error) {
	var info iconInfo
	if r, _, err := procGetIconInfo.Call(uintptr(icon), uintptr(unsafe.Pointer(&info))); r == 0 {
		return nil, fmt.Errorf("appicon: GetIconInfo: %w", err)
	}
	// GetIconInfo makes copies of the bitmaps, which the caller owns.
	defer procDeleteObject.Call(uintptr(info.hbmMask))
	if info.hbmColor != 0 {
		defer procDeleteObject.Call(uintptr(info.hbmColor))
	}

	dc, _, err := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		return nil, fmt.Errorf("appicon: CreateCompatibleDC: %w", err)
	}
	defer procDeleteDC.Call(dc)

	mask, w, maskH, err := readBitmap(dc, info.hbmMask)
	if err != nil {
		return nil, err
	}
	if info.hbmColor == 0 {
		// A monochrome icon: the mask bitmap is twice the icon's height,
		// the AND mask above the XOR (color) mask.
		h := maskH / 2
		return fromBGRA(mask[w*h*4:], mask[:w*h*4], w, h), nil
	}
	color, cw, ch, err := readBitmap(dc, info.hbmColor)
	if err != nil {
		return nil, err
	}
	if cw != w || ch != maskH {
		mask = nil // not expected; the icon is then drawn opaque
	}
	return fromBGRA(color, mask, cw, ch), nil
}

// readBitmap returns the pixels of bm as top-down 32-bit BGRA. Monochrome
// bitmaps come back black and white with alpha 0.
func readBitmap(dc uintptr, bm windows.Handle) (pix []byte, w, h int, err error) {
	var b bitmap
	if r, _, err := procGetObjectW.Call(uintptr(bm), unsafe.Sizeof(b), uintptr(unsafe.Pointer(&b))); r == 0 {
		return nil, 0, 0, fmt.Errorf("appicon: GetObject: %w", err)
	}
	w, h = int(b.bmWidth), int(b.bmHeight)
	if w <= 0 || h <= 0 || w > 2*maxIconSize || h > 4*maxIconSize {
		return nil, 0, 0, fmt.Errorf("appicon: unexpected icon bitmap size %dx%d", w, h)
	}
	bi := bitmapInfo{
		biWidth:       int32(w),
		biHeight:      -int32(h), // negative: top-down rows
		biPlanes:      1,
		biBitCount:    32,
		biCompression: biRGB,
	}
	bi.biSize = uint32(unsafe.Offsetof(bi.colors))
	pix = make([]byte, w*h*4)
	if r, _, err := procGetDIBits.Call(dc, uintptr(bm), 0, uintptr(h),
		uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&bi)), dibRGBColors); int(int32(r)) != h {
		return nil, 0, 0, fmt.Errorf("appicon: GetDIBits copied %d of %d rows: %w", int32(r), h, err)
	}
	return pix, w, h, nil
}
