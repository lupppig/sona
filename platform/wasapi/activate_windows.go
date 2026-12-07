//go:build windows && (amd64 || arm64)

package wasapi

import (
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	mmdevapi                        = syscall.NewLazyDLL("mmdevapi.dll")
	procActivateAudioInterfaceAsync = mmdevapi.NewProc("ActivateAudioInterfaceAsync")

	iidIActivateAudioInterfaceCompletionHandler = mustGUID("41D949AB-9862-444A-80F6-C261334DA5EB")
	iidIAgileObject                             = mustGUID("94EA2B94-E9CC-49E0-C0FF-EE64CA8F5B90")
)

const (
	// IActivateAudioInterfaceAsyncOperation
	activateOpGetActivateResult = 3

	audioClientActivationTypeProcessLoopback = 1
	processLoopbackModeIncludeTargetTree     = 0
	vtBlob                                   = 65

	// activationTimeout bounds the wait for Windows to finish activating.
	// Activation normally completes within milliseconds.
	activationTimeout = 5 * time.Second
)

// virtualDeviceProcessLoopback is VIRTUAL_AUDIO_DEVICE_PROCESS_LOOPBACK.
const virtualDeviceProcessLoopback = `VAD\Process_Loopback`

// processLoopbackParams mirrors AUDIOCLIENT_ACTIVATION_PARAMS with its
// AUDIOCLIENT_PROCESS_LOOPBACK_PARAMS union member.
type processLoopbackParams struct {
	activationType  uint32
	targetProcessID uint32
	loopbackMode    uint32
}

// blobPropVariant mirrors a PROPVARIANT holding a VT_BLOB: on 64-bit the
// BLOB's size is at offset 8 and its data pointer at offset 16.
type blobPropVariant struct {
	vt   uint16
	_    [3]uint16
	size uint32
	_    uint32
	data unsafe.Pointer
}

// activateProcessLoopback returns an IAudioClient that captures the audio
// of process pid and its child processes. The client has no mix format;
// the caller chooses one in Initialize.
func activateProcessLoopback(pid uint32) (comObject, error) {
	if err := procActivateAudioInterfaceAsync.Find(); err != nil {
		return nil, fmt.Errorf("wasapi: process loopback needs Windows 10 or later: %w", err)
	}
	h := newActivationHandler()
	h.params = processLoopbackParams{
		activationType:  audioClientActivationTypeProcessLoopback,
		targetProcessID: pid,
		loopbackMode:    processLoopbackModeIncludeTargetTree,
	}
	h.pv = blobPropVariant{vt: vtBlob, size: uint32(unsafe.Sizeof(h.params)), data: unsafe.Pointer(&h.params)}
	h.path, _ = syscall.UTF16PtrFromString(virtualDeviceProcessLoopback)

	var op comObject
	hr, _, _ := procActivateAudioInterfaceAsync.Call(
		uintptr(unsafe.Pointer(h.path)), uintptr(unsafe.Pointer(&iidIAudioClient)),
		uintptr(unsafe.Pointer(&h.pv)), uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&op)))
	if err := check("ActivateAudioInterfaceAsync", hr); err != nil {
		h.forget()
		return nil, err
	}
	defer release(op)

	select {
	case <-h.done:
		h.forget()
	case <-time.After(activationTimeout):
		// Windows still holds h and may yet call it or read its
		// parameters, so it stays registered, and therefore reachable, for
		// the life of the process.
		return nil, fmt.Errorf("wasapi: process loopback activation did not complete within %v", activationTimeout)
	}

	var result uintptr
	var client comObject
	if err := check("IActivateAudioInterfaceAsyncOperation.GetActivateResult", comCall(op, activateOpGetActivateResult,
		uintptr(unsafe.Pointer(&result)), uintptr(unsafe.Pointer(&client)))); err != nil {
		return nil, err
	}
	if err := check("process loopback activation", result); err != nil {
		release(client)
		return nil, err
	}
	return client, nil
}

// activationHandler is a Go implementation of
// IActivateAudioInterfaceCompletionHandler. Like notificationClient, its
// lifetime is managed by Go rather than by COM reference counting, and the
// callback finds it again through a registry keyed by its address.
//
// Windows requires the handler to be agile (callable from any apartment),
// which it is: it touches only a channel. It says so by answering
// QueryInterface for IAgileObject.
type activationHandler struct {
	vtbl *activationVtbl
	done chan struct{} // closed by ActivateCompleted

	// The activation arguments live here so they stay valid for as long
	// as Windows might read them: until completion, or forever if
	// activation times out.
	params processLoopbackParams
	pv     blobPropVariant
	path   *uint16
}

type activationVtbl struct {
	queryInterface, addRef, release uintptr
	activateCompleted               uintptr
}

var (
	activationVtblOnce sync.Once
	activationVtblPtr  *activationVtbl
	activationHandlers sync.Map // uintptr -> *activationHandler
)

func newActivationHandler() *activationHandler {
	activationVtblOnce.Do(func() {
		activationVtblPtr = &activationVtbl{
			queryInterface: syscall.NewCallback(func(this uintptr, riid *guid, ppv *uintptr) uintptr {
				return staticQueryInterface(this, riid, ppv, &iidIActivateAudioInterfaceCompletionHandler, &iidIAgileObject)
			}),
			addRef:  syscall.NewCallback(staticAddRefRelease),
			release: syscall.NewCallback(staticAddRefRelease),
			activateCompleted: syscall.NewCallback(func(this, op uintptr) uintptr {
				if h, ok := activationHandlers.Load(this); ok {
					close(h.(*activationHandler).done)
				}
				return 0
			}),
		}
	})
	h := &activationHandler{vtbl: activationVtblPtr, done: make(chan struct{})}
	activationHandlers.Store(uintptr(unsafe.Pointer(h)), h)
	return h
}

func (h *activationHandler) forget() { activationHandlers.Delete(uintptr(unsafe.Pointer(h))) }
