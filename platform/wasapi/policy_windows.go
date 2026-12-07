//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"github.com/lupppig/sona"
)

// Per-application default devices use IAudioPolicyConfig, the interface
// behind Windows' "App volume and device preferences" settings page. It is
// undocumented. Its layout here follows the one EarTrumpet, an open-source
// volume mixer, has used since Windows 10 1803; its interface ID changed in
// build 21390, so both are tried. Hardware tests check the behaviour.

var (
	combase                       = syscall.NewLazyDLL("combase.dll")
	procRoGetActivationFactory    = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString       = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString       = combase.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuffer = combase.NewProc("WindowsGetStringRawBuffer")

	audioPolicyConfigIIDs = []guid{
		mustGUID("AB3D4648-E242-459F-B02F-541C70306324"), // build 21390 and later
		mustGUID("2A59116D-6C4F-45E0-A74F-707E3FEF9258"), // earlier builds
	}
)

const (
	audioPolicyConfigClass = "Windows.Media.Internal.AudioPolicyConfig"

	// IAudioPolicyConfig vtable indices: IInspectable's six methods, then
	// nineteen that Sona doesn't use.
	policySetPersistedDefaultAudioEndpoint = 25
	policyGetPersistedDefaultAudioEndpoint = 26

	eMultimedia = 1

	// The policy takes and returns device interface paths rather than
	// endpoint IDs: the ID wrapped in this prefix and the render interface
	// class suffix.
	mmdevapiPathPrefix = `\\?\SWD#MMDEVAPI#`
	renderPathSuffix   = `#{e6327cad-dcec-4949-ae8a-991e976a79d2}`
)

// ErrAppRoutingUnavailable means this Windows build doesn't offer the
// per-application default device interface Sona knows.
var ErrAppRoutingUnavailable = errors.New("wasapi: per-application default devices are not available on this Windows build")

// SetAppOutput asks Windows to play process pid's audio on device id
// instead of the default output device. An empty id removes the
// preference, returning the application to the default device.
//
// This moves the application's own output, so unlike CaptureProcess the
// audio isn't duplicated and Sona adds no latency. It is the same setting
// as Windows' "App volume and device preferences" page:
//
//   - Windows stores it per application executable, not per process, and
//     keeps it across restarts until it is removed. Setting it through one
//     process of an executable sets it for all of them.
//   - Windows only accepts processes that have already used audio; others
//     fail with E_INVALIDARG. Sessions lists processes that qualify.
//   - It only affects audio the application plays on the default device.
//     Applications that let the user choose an output device are not
//     moved while a specific device is chosen.
//   - Most applications follow the change immediately; some only when they
//     next open an audio stream.
//
// It relies on an undocumented Windows interface (see
// docs/PLATFORM_SUPPORT.md); ErrAppRoutingUnavailable reports that it is
// missing.
func SetAppOutput(pid uint32, id sona.DeviceID) error {
	leave, err := enterMTA()
	if err != nil {
		return err
	}
	defer leave()
	policy, err := audioPolicyConfig()
	if err != nil {
		return err
	}
	defer release(policy)

	var path uintptr // a null HSTRING removes the preference
	if id != "" {
		h, err := newHString(mmdevapiPathPrefix + string(id) + renderPathSuffix)
		if err != nil {
			return err
		}
		defer deleteHString(h)
		path = h
	}
	// Set both roles, as the settings page does: applications choose the
	// role they open their default device for.
	for _, role := range []uintptr{eConsole, eMultimedia} {
		err := check("IAudioPolicyConfig.SetPersistedDefaultAudioEndpoint",
			comCall(policy, policySetPersistedDefaultAudioEndpoint, uintptr(pid), eRender, role, path))
		if isHRESULT(err, eInvalidArg) {
			return fmt.Errorf("%w (Windows refuses processes that have not used audio yet, and unknown devices)", err)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// AppOutput returns the output device Windows has been asked to use for
// process pid, or "" if it uses the default device.
func AppOutput(pid uint32) (sona.DeviceID, error) {
	leave, err := enterMTA()
	if err != nil {
		return "", err
	}
	defer leave()
	policy, err := audioPolicyConfig()
	if err != nil {
		return "", err
	}
	defer release(policy)

	var h uintptr
	if err := check("IAudioPolicyConfig.GetPersistedDefaultAudioEndpoint",
		comCall(policy, policyGetPersistedDefaultAudioEndpoint, uintptr(pid), eRender, eMultimedia, uintptr(unsafe.Pointer(&h)))); err != nil {
		return "", err
	}
	defer deleteHString(h)
	path := hStringValue(h)
	id := strings.TrimSuffix(strings.TrimPrefix(path, mmdevapiPathPrefix), renderPathSuffix)
	if path != "" && id == path {
		return "", fmt.Errorf("wasapi: unexpected device path %q from audio policy", path)
	}
	return sona.DeviceID(id), nil
}

func audioPolicyConfig() (comObject, error) {
	if err := procRoGetActivationFactory.Find(); err != nil {
		return nil, ErrAppRoutingUnavailable
	}
	class, err := newHString(audioPolicyConfigClass)
	if err != nil {
		return nil, err
	}
	defer deleteHString(class)
	for i := range audioPolicyConfigIIDs {
		var obj comObject
		hr, _, _ := procRoGetActivationFactory.Call(class, uintptr(unsafe.Pointer(&audioPolicyConfigIIDs[i])), uintptr(unsafe.Pointer(&obj)))
		if err := check("RoGetActivationFactory", hr); err == nil {
			return obj, nil
		} else if !isHRESULT(err, eNoInterface) && !isHRESULT(err, regdbEClassNotReg) {
			return nil, err
		}
	}
	return nil, ErrAppRoutingUnavailable
}

const regdbEClassNotReg = 0x80040154

// newHString creates a Windows Runtime string, which must be freed with
// deleteHString.
func newHString(s string) (uintptr, error) {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h uintptr
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	return h, check("WindowsCreateString", hr)
}

func deleteHString(h uintptr) {
	if h != 0 {
		procWindowsDeleteString.Call(h)
	}
}

// hStringValue returns h's contents; a null HSTRING is the empty string.
func hStringValue(h uintptr) string {
	if h == 0 {
		return ""
	}
	var n uint32
	p, _, _ := procWindowsGetStringRawBuffer.Call(h, uintptr(unsafe.Pointer(&n)))
	if p == 0 || n == 0 {
		return ""
	}
	// p points into h, which the caller keeps alive; reading it through
	// &p avoids converting a uintptr directly to a pointer.
	buf := *(**uint16)(unsafe.Pointer(&p))
	return syscall.UTF16ToString(unsafe.Slice(buf, n))
}
