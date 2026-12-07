//go:build windows && (amd64 || arm64)

package wasapi

import (
	"sync"
	"syscall"
	"unsafe"
)

var (
	iidIUnknown              = mustGUID("00000000-0000-0000-C000-000000000046")
	iidIMMNotificationClient = mustGUID("7991EEC9-7E89-4D85-8390-6C703CEC60C0")
)

// notificationClient is a Go implementation of IMMNotificationClient. COM
// sees a pointer to it whose first word is the vtable pointer.
//
// Windows invokes the methods on its own threads. Each method only calls
// changed, which must not block: Microsoft requires notification callbacks
// to return promptly and not call back into the device enumerator.
//
// The object's lifetime is managed by its owner, not by COM reference
// counting: the owner keeps it reachable from registration until
// UnregisterEndpointNotificationCallback has returned.
type notificationClient struct {
	vtbl    *notificationVtbl
	changed func()
}

type notificationVtbl struct {
	queryInterface, addRef, release                      uintptr
	onDeviceStateChanged, onDeviceAdded, onDeviceRemoved uintptr
	onDefaultDeviceChanged, onPropertyValueChanged       uintptr
}

var (
	// syscall.NewCallback slots are a limited, never-freed resource, so
	// one vtable is built once and shared by every client.
	notifyVtblOnce sync.Once
	notifyVtbl     *notificationVtbl

	// clients maps the COM this pointer back to its Go object, which avoids
	// converting the callback's uintptr back into a Go pointer.
	clients sync.Map // uintptr -> *notificationClient
)

func newNotificationClient(changed func()) *notificationClient {
	notifyVtblOnce.Do(func() {
		notifyVtbl = &notificationVtbl{
			queryInterface: syscall.NewCallback(func(this uintptr, riid *guid, ppv *uintptr) uintptr {
				return staticQueryInterface(this, riid, ppv, &iidIMMNotificationClient)
			}),
			addRef:  syscall.NewCallback(staticAddRefRelease),
			release: syscall.NewCallback(staticAddRefRelease),
			// All five notifications mean "the device set may have
			// changed"; the backend re-reads the full state rather than
			// interpreting each event.
			onDeviceStateChanged:   syscall.NewCallback(func(this uintptr, _ *uint16, _ uintptr) uintptr { return notifyChanged(this) }),
			onDeviceAdded:          syscall.NewCallback(func(this uintptr, _ *uint16) uintptr { return notifyChanged(this) }),
			onDeviceRemoved:        syscall.NewCallback(func(this uintptr, _ *uint16) uintptr { return notifyChanged(this) }),
			onDefaultDeviceChanged: syscall.NewCallback(func(this, _, _ uintptr, _ *uint16) uintptr { return notifyChanged(this) }),
			// PROPERTYKEY is larger than a register, so it arrives by
			// reference. Property changes include mix-format changes.
			onPropertyValueChanged: syscall.NewCallback(func(this uintptr, _ *uint16, _ uintptr) uintptr { return notifyChanged(this) }),
		}
	})
	c := &notificationClient{vtbl: notifyVtbl, changed: changed}
	clients.Store(uintptr(unsafe.Pointer(c)), c)
	return c
}

// forget removes c from the callback registry. Call it only after COM no
// longer holds c.
func (c *notificationClient) forget() { clients.Delete(uintptr(unsafe.Pointer(c))) }

// staticQueryInterface implements QueryInterface for a Go-owned COM object
// that implements IUnknown and the interfaces in iids.
func staticQueryInterface(this uintptr, riid *guid, ppv *uintptr, iids ...*guid) uintptr {
	if *riid == iidIUnknown {
		*ppv = this
		return 0
	}
	for _, iid := range iids {
		if *riid == *iid {
			*ppv = this
			return 0
		}
	}
	*ppv = 0
	return eNoInterface
}

// staticAddRefRelease implements AddRef and Release for a Go-owned COM
// object. It returns a constant count: the Go owner, not COM, decides when
// the object dies.
func staticAddRefRelease(this uintptr) uintptr { return 1 }

func notifyChanged(this uintptr) uintptr {
	if c, ok := clients.Load(this); ok {
		c.(*notificationClient).changed()
	}
	return 0
}

func registerNotifications(en comObject, c *notificationClient) error {
	return check("RegisterEndpointNotificationCallback", comCall(en, enumRegisterNotification, uintptr(unsafe.Pointer(c))))
}

func unregisterNotifications(en comObject, c *notificationClient) error {
	return check("UnregisterEndpointNotificationCallback", comCall(en, enumUnregisterNotification, uintptr(unsafe.Pointer(c))))
}
