//go:build windows && (amd64 || arm64)

package wasapi

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	version                     = syscall.NewLazyDLL("version.dll")
	procGetFileVersionInfoSizeW = version.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfoW     = version.NewProc("GetFileVersionInfoW")
	procVerQueryValueW          = version.NewProc("VerQueryValueW")
)

// AppName returns the name an executable gives itself in its version
// resource ("Spotify", "Google Chrome"), as Windows shows in the volume
// mixer. It falls back to the file name without its extension.
func AppName(executable string) string {
	if name := fileDescription(executable); name != "" {
		return name
	}
	base := filepath.Base(executable)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func fileDescription(path string) string {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	size, _, _ := procGetFileVersionInfoSizeW.Call(uintptr(unsafe.Pointer(p)), 0)
	if size == 0 {
		return ""
	}
	info := make([]byte, size)
	if r, _, _ := procGetFileVersionInfoW.Call(uintptr(unsafe.Pointer(p)), 0, size, uintptr(unsafe.Pointer(&info[0]))); r == 0 {
		return ""
	}
	// The string table is chosen by the first language/code page pair in
	// the translation table.
	var tr *[2]uint16
	var n uint32
	if !verQuery(info, `\VarFileInfo\Translation`, unsafe.Pointer(&tr), &n) || n < 4 {
		return ""
	}
	key := `\StringFileInfo\` + hex4(tr[0]) + hex4(tr[1]) + `\FileDescription`
	var desc *uint16
	if !verQuery(info, key, unsafe.Pointer(&desc), &n) || n == 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(unsafe.Slice(desc, n)))
}

// verQuery calls VerQueryValueW. out receives a pointer into info.
func verQuery(info []byte, key string, out unsafe.Pointer, n *uint32) bool {
	k, err := syscall.UTF16PtrFromString(key)
	if err != nil {
		return false
	}
	r, _, _ := procVerQueryValueW.Call(uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(k)), uintptr(out), uintptr(unsafe.Pointer(n)))
	return r != 0
}

func hex4(v uint16) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[v>>12], digits[v>>8&0xf], digits[v>>4&0xf], digits[v&0xf]})
}
