//go:build windows && (amd64 || arm64)

package wasapi

// Minimal COM plumbing. Only what the WASAPI calls in this package need is
// here; it is not a general-purpose COM binding.
//
// 64-bit only: every argument, including 64-bit REFERENCE_TIME values, fits
// in one register-sized uintptr, which the 386 calling convention doesn't
// guarantee.

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	ole32                = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
	procPropVariantClear = ole32.NewProc("PropVariantClear")
)

const (
	coinitMultithreaded = 0x0
	clsctxAll           = 0x17
	sFalse              = 0x1 // CoInitializeEx: already initialized on this thread
	rpcEChangedMode     = 0x80010106
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// mustGUID parses the canonical "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx"
// form. It panics on malformed input; all callers pass constants.
func mustGUID(s string) guid {
	var g guid
	var d4 [8]uint8
	n, err := fmt.Sscanf(s, "%08x-%04x-%04x-%02x%02x-%02x%02x%02x%02x%02x%02x",
		&g.Data1, &g.Data2, &g.Data3, &d4[0], &d4[1], &d4[2], &d4[3], &d4[4], &d4[5], &d4[6], &d4[7])
	if err != nil || n != 11 {
		panic("wasapi: bad GUID " + s)
	}
	g.Data4 = d4
	return g
}

// hresultError reports a failed COM or WASAPI call.
type hresultError struct {
	op string
	hr uint32
}

func (e *hresultError) Error() string {
	if name, ok := hresultNames[e.hr]; ok {
		return fmt.Sprintf("wasapi: %s: %s (0x%08X)", e.op, name, e.hr)
	}
	return fmt.Sprintf("wasapi: %s: HRESULT 0x%08X", e.op, e.hr)
}

const (
	audclntEDeviceInvalidated = 0x88890004
	audclntEUnsupportedFormat = 0x88890008
	audclntEDeviceInUse       = 0x8889000A
	audclntEServiceNotRunning = 0x88890010
	eNotFound                 = 0x80070490
	eAccessDenied             = 0x80070005
	eInvalidArg               = 0x80070057
	eNoInterface              = 0x80004002
)

var hresultNames = map[uint32]string{
	audclntEDeviceInvalidated: "AUDCLNT_E_DEVICE_INVALIDATED",
	audclntEUnsupportedFormat: "AUDCLNT_E_UNSUPPORTED_FORMAT",
	audclntEDeviceInUse:       "AUDCLNT_E_DEVICE_IN_USE",
	audclntEServiceNotRunning: "AUDCLNT_E_SERVICE_NOT_RUNNING",
	eNotFound:                 "E_NOTFOUND",
	eAccessDenied:             "E_ACCESSDENIED",
	eInvalidArg:               "E_INVALIDARG",
	eNoInterface:              "E_NOINTERFACE",
}

func check(op string, hr uintptr) error {
	if int32(hr) < 0 {
		return &hresultError{op: op, hr: uint32(hr)}
	}
	return nil
}

// isHRESULT reports whether err is, or wraps, a COM failure with the given
// code.
func isHRESULT(err error, hr uint32) bool {
	var e *hresultError
	return errors.As(err, &e) && e.hr == hr
}

// comObject is a pointer to a COM interface: memory owned by COM whose
// first word points to the interface's method table.
type comObject unsafe.Pointer

// comCall invokes method index m of obj's vtable.
//
// uintptrescapes makes the compiler treat each uintptr argument that was
// converted from a pointer at the call site as a live pointer that escapes,
// so the referenced memory is on the heap and cannot move or be collected
// during the call. It allocates, so it is for control-plane calls only.
//
//go:uintptrescapes
func comCall(obj comObject, m int, args ...uintptr) uintptr {
	fn := method(obj, m)
	var a [10]uintptr
	a[0] = uintptr(obj)
	n := 1 + copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n]...)
	return r
}

// method returns the address of method index m of obj's vtable.
//
// Per-period calls on the audio thread use it with syscall.SyscallN
// directly, converting pointers to uintptr in the call expression itself.
// That is the form unsafe's rules guarantee, and unlike comCall it doesn't
// heap-allocate an argument slice.
func method(obj comObject, m int) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	return *(*uintptr)(unsafe.Add(vtbl, m*int(unsafe.Sizeof(uintptr(0)))))
}

// release calls IUnknown::Release if obj is non-nil.
func release(obj comObject) {
	if obj != nil {
		comCall(obj, 2)
	}
}

// queryInterface calls IUnknown::QueryInterface.
func queryInterface(obj comObject, iid *guid) (comObject, error) {
	var out comObject
	hr := comCall(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, check("QueryInterface", hr)
}

// enterMTA locks the calling goroutine to its OS thread and joins the
// process's multithreaded COM apartment. COM objects created in the MTA can
// be used from any MTA thread, which is what lets the backend create
// devices on one goroutine and render on another. The returned function
// undoes both steps and must be called on the same goroutine.
func enterMTA() (leave func(), err error) {
	runtime.LockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
	if uint32(hr) == rpcEChangedMode {
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("wasapi: thread already initialized as a single-threaded COM apartment")
	}
	if err := check("CoInitializeEx", hr); err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	return func() {
		procCoUninitialize.Call()
		runtime.UnlockOSThread()
	}, nil
}

func coCreateInstance(clsid, iid *guid) (comObject, error) {
	var out comObject
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(clsid)), 0, clsctxAll,
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, check("CoCreateInstance", hr)
}

// takeCoTaskString converts a COM-allocated UTF-16 string and frees it.
func takeCoTaskString(p *uint16) string {
	if p == nil {
		return ""
	}
	s := utf16PtrToString(p)
	procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return s
}

func utf16PtrToString(p *uint16) string {
	n := 0
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; n++ {
		ptr = unsafe.Add(ptr, 2)
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}
