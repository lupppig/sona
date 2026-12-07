//go:build windows && (amd64 || arm64)

package wasapi

import (
	"fmt"
	"syscall"
	"unsafe"

	"github.com/lupppig/sona"
)

var (
	clsidMMDeviceEnumerator = mustGUID("BCDE0395-E52F-467C-8E3D-C4579291692E")
	iidIMMDeviceEnumerator  = mustGUID("A95664D2-9614-4F35-A746-DE8DB63617E6")
	iidIAudioClient         = mustGUID("1CB9AD4C-DBFA-4C32-B178-C2F568A703B2")

	pkeyDeviceFriendlyName = propertyKey{mustGUID("A45C254E-DF1C-4EFD-8020-67D146A850E0"), 14}
)

// EDataFlow, ERole and device-state values from mmdeviceapi.h.
const (
	eRender           = 0
	eConsole          = 0
	deviceStateActive = 0x1
	stgmRead          = 0
	vtLPWSTR          = 31
)

// Vtable indices.
const (
	// IMMDeviceEnumerator
	enumEnumAudioEndpoints      = 3
	enumGetDefaultAudioEndpoint = 4
	enumGetDevice               = 5
	enumRegisterNotification    = 6
	enumUnregisterNotification  = 7
	// IMMDeviceCollection
	collGetCount = 3
	collItem     = 4
	// IMMDevice
	devActivate          = 3
	devOpenPropertyStore = 4
	devGetID             = 5
	// IPropertyStore
	propsGetValue = 5
)

type propertyKey struct {
	fmtid guid
	pid   uint32
}

// propVariant mirrors PROPVARIANT's 64-bit layout: a type tag, padding, and
// a 16-byte value union of which only the first word is read here.
type propVariant struct {
	vt  uint16
	_   [3]uint16
	val unsafe.Pointer
	_   uintptr
}

// Device describes an active Windows audio output endpoint.
type Device struct {
	// ID is the endpoint ID string. It is stable across reboots and
	// reconnects, so routes keyed by it survive a device being unplugged.
	ID sona.DeviceID
	// Name is the user-visible name, e.g. "Speakers (Realtek Audio)".
	Name string
	// Format is the endpoint's shared-mode mix format. Outputs render at
	// this rate and channel count so Windows doesn't resample again.
	Format sona.Format
	// Default reports whether this is the default console output device.
	Default bool
}

// OutputDevices returns the active output endpoints.
func OutputDevices() ([]Device, error) {
	leave, err := enterMTA()
	if err != nil {
		return nil, err
	}
	defer leave()
	en, err := newEnumerator()
	if err != nil {
		return nil, err
	}
	defer release(en)
	return listOutputDevices(en)
}

func newEnumerator() (comObject, error) {
	return coCreateInstance(&clsidMMDeviceEnumerator, &iidIMMDeviceEnumerator)
}

func listOutputDevices(en comObject) ([]Device, error) {
	defaultID, err := defaultOutputID(en)
	if err != nil {
		return nil, err
	}
	var devices []Device
	err = eachActiveOutput(en, func(dev comObject) error {
		d, err := describeDevice(dev)
		if err != nil {
			return err
		}
		d.Default = d.ID == defaultID
		devices = append(devices, d)
		return nil
	})
	return devices, err
}

// eachActiveOutput calls fn for every active output endpoint. dev is only
// valid during the call. A device can disappear between enumeration and
// inspection, so errors saying so are skipped rather than failing the
// whole listing.
func eachActiveOutput(en comObject, fn func(dev comObject) error) error {
	var coll comObject
	if err := check("EnumAudioEndpoints", comCall(en, enumEnumAudioEndpoints, eRender, deviceStateActive, uintptr(unsafe.Pointer(&coll)))); err != nil {
		return err
	}
	defer release(coll)
	var count uint32
	if err := check("IMMDeviceCollection.GetCount", comCall(coll, collGetCount, uintptr(unsafe.Pointer(&count)))); err != nil {
		return err
	}
	for i := uint32(0); i < count; i++ {
		var dev comObject
		if err := check("IMMDeviceCollection.Item", comCall(coll, collItem, uintptr(i), uintptr(unsafe.Pointer(&dev)))); err != nil {
			return err
		}
		err := fn(dev)
		release(dev)
		if err != nil && !isHRESULT(err, audclntEDeviceInvalidated) && !isHRESULT(err, eNotFound) {
			return err
		}
	}
	return nil
}

// defaultOutputID returns "" when the system has no output device.
func defaultOutputID(en comObject) (sona.DeviceID, error) {
	var dev comObject
	err := check("GetDefaultAudioEndpoint", comCall(en, enumGetDefaultAudioEndpoint, eRender, eConsole, uintptr(unsafe.Pointer(&dev))))
	if isHRESULT(err, eNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer release(dev)
	return deviceID(dev)
}

func deviceID(dev comObject) (sona.DeviceID, error) {
	var p *uint16
	if err := check("IMMDevice.GetId", comCall(dev, devGetID, uintptr(unsafe.Pointer(&p)))); err != nil {
		return "", err
	}
	return sona.DeviceID(takeCoTaskString(p)), nil
}

func deviceByID(en comObject, id sona.DeviceID) (comObject, error) {
	p, err := syscall.UTF16PtrFromString(string(id))
	if err != nil {
		return nil, err
	}
	var dev comObject
	err = check("IMMDeviceEnumerator.GetDevice", comCall(en, enumGetDevice, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&dev))))
	return dev, err
}

func describeDevice(dev comObject) (Device, error) {
	id, err := deviceID(dev)
	if err != nil {
		return Device{}, err
	}
	name, err := friendlyName(dev)
	if err != nil {
		return Device{}, err
	}
	client, err := activateAudioClient(dev)
	if err != nil {
		return Device{}, err
	}
	defer release(client)
	mix, err := mixFormat(client)
	if err != nil {
		return Device{}, err
	}
	return Device{
		ID:     id,
		Name:   name,
		Format: sona.Format{SampleRate: int(mix.SamplesPerSec), Channels: int(mix.Channels)},
	}, nil
}

func friendlyName(dev comObject) (string, error) {
	var store comObject
	if err := check("IMMDevice.OpenPropertyStore", comCall(dev, devOpenPropertyStore, stgmRead, uintptr(unsafe.Pointer(&store)))); err != nil {
		return "", err
	}
	defer release(store)
	var pv propVariant
	if err := check("IPropertyStore.GetValue", comCall(store, propsGetValue, uintptr(unsafe.Pointer(&pkeyDeviceFriendlyName)), uintptr(unsafe.Pointer(&pv)))); err != nil {
		return "", err
	}
	defer procPropVariantClear.Call(uintptr(unsafe.Pointer(&pv)))
	if pv.vt != vtLPWSTR || pv.val == nil {
		return "", nil
	}
	return utf16PtrToString((*uint16)(pv.val)), nil
}

func activateAudioClient(dev comObject) (comObject, error) {
	return activate(dev, &iidIAudioClient)
}

// activate calls IMMDevice::Activate for the interface iid.
func activate(dev comObject, iid *guid) (comObject, error) {
	var obj comObject
	err := check("IMMDevice.Activate", comCall(dev, devActivate,
		uintptr(unsafe.Pointer(iid)), clsctxAll, 0, uintptr(unsafe.Pointer(&obj))))
	return obj, err
}

// waveFormatExtensible mirrors WAVEFORMATEXTENSIBLE. Go's natural alignment
// reproduces the C layout (offsets 0, 2, 4, 8, 12, 14, 16, 18, 20, 24).
type waveFormatExtensible struct {
	FormatTag          uint16
	Channels           uint16
	SamplesPerSec      uint32
	AvgBytesPerSec     uint32
	BlockAlign         uint16
	BitsPerSample      uint16
	Size               uint16 // bytes after the WAVEFORMATEX part
	ValidBitsPerSample uint16
	ChannelMask        uint32
	SubFormat          guid
}

const (
	waveFormatExtensibleTag = 0xFFFE
	waveFormatExtraSize     = 22
)

var ksDataFormatSubtypeIEEEFloat = mustGUID("00000003-0000-0010-8000-00AA00389B71")

// mixFormat returns the shared-mode mix format. Only the rate, channel
// count and channel mask are used: streams are always opened as float32
// with Windows converting if the mix format differs.
func mixFormat(client comObject) (waveFormatExtensible, error) {
	var p *waveFormatExtensible
	if err := check("IAudioClient.GetMixFormat", comCall(client, clientGetMixFormat, uintptr(unsafe.Pointer(&p)))); err != nil {
		return waveFormatExtensible{}, err
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	f := waveFormatExtensible{
		FormatTag:     p.FormatTag,
		Channels:      p.Channels,
		SamplesPerSec: p.SamplesPerSec,
	}
	if p.FormatTag == waveFormatExtensibleTag && p.Size >= waveFormatExtraSize {
		f.ChannelMask = p.ChannelMask
	}
	if f.Channels == 0 || f.SamplesPerSec == 0 {
		return f, fmt.Errorf("wasapi: device reported an empty mix format")
	}
	return f, nil
}

// float32Format returns a WAVEFORMATEXTENSIBLE describing interleaved
// float32 at the given rate and channel layout.
func float32Format(rate, channels int, mask uint32) waveFormatExtensible {
	return waveFormatExtensible{
		FormatTag:          waveFormatExtensibleTag,
		Channels:           uint16(channels),
		SamplesPerSec:      uint32(rate),
		AvgBytesPerSec:     uint32(rate * channels * 4),
		BlockAlign:         uint16(channels * 4),
		BitsPerSample:      32,
		Size:               waveFormatExtraSize,
		ValidBitsPerSample: 32,
		ChannelMask:        mask,
		SubFormat:          ksDataFormatSubtypeIEEEFloat,
	}
}
