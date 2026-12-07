//go:build windows && (amd64 || arm64)

package wasapi

import (
	"sync/atomic"
	"syscall"
	"testing"
	"unsafe"
)

// TestNotificationClientVtable calls the Go IMMNotificationClient through
// its vtable the way Windows does, checking the callback ABI without
// needing a device change.
func TestNotificationClientVtable(t *testing.T) {
	var calls atomic.Int32
	c := newNotificationClient(func() { calls.Add(1) })
	defer c.forget()
	obj := comObject(unsafe.Pointer(c))

	var out uintptr
	if hr := comCall(obj, 0, uintptr(unsafe.Pointer(&iidIMMNotificationClient)), uintptr(unsafe.Pointer(&out))); hr != 0 || out != uintptr(unsafe.Pointer(c)) {
		t.Fatalf("QueryInterface(IMMNotificationClient) = 0x%x, %x", hr, out)
	}
	if hr := comCall(obj, 0, uintptr(unsafe.Pointer(&iidIAudioClient)), uintptr(unsafe.Pointer(&out))); hr != eNoInterface || out != 0 {
		t.Fatalf("QueryInterface(IAudioClient) = 0x%x, %x; want E_NOINTERFACE", hr, out)
	}
	if n := comCall(obj, 1); n == 0 {
		t.Fatal("AddRef returned 0")
	}

	id, _ := syscall.UTF16PtrFromString("{0.0.0.00000000}.{test}")
	key := pkeyDeviceFriendlyName
	comCall(obj, 3, uintptr(unsafe.Pointer(id)), deviceStateActive) // OnDeviceStateChanged
	comCall(obj, 4, uintptr(unsafe.Pointer(id)))                    // OnDeviceAdded
	comCall(obj, 5, uintptr(unsafe.Pointer(id)))                    // OnDeviceRemoved
	comCall(obj, 6, eRender, eConsole, uintptr(unsafe.Pointer(id))) // OnDefaultDeviceChanged
	comCall(obj, 7, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&key)))
	if got := calls.Load(); got != 5 {
		t.Fatalf("change callback ran %d times, want 5", got)
	}

	c.forget()
	comCall(obj, 4, uintptr(unsafe.Pointer(id)))
	if got := calls.Load(); got != 5 {
		t.Fatal("callback ran after forget")
	}
}
