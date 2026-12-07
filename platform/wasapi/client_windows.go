//go:build windows && (amd64 || arm64)

package wasapi

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"github.com/lupppig/sona"
)

var (
	iidIAudioRenderClient  = mustGUID("F294ACFC-3146-4483-A7BF-ADDCA7C260E2")
	iidIAudioCaptureClient = mustGUID("C8ADBD64-E71E-48A0-A4DE-185C395CD317")

	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateEventW = kernel32.NewProc("CreateEventW")
	procSetEvent     = kernel32.NewProc("SetEvent")

	avrt                                = syscall.NewLazyDLL("avrt.dll")
	procAvSetMmThreadCharacteristicsW   = avrt.NewProc("AvSetMmThreadCharacteristicsW")
	procAvRevertMmThreadCharacteristics = avrt.NewProc("AvRevertMmThreadCharacteristics")
)

// Vtable indices.
const (
	// IAudioClient
	clientInitialize        = 3
	clientGetBufferSize     = 4
	clientGetCurrentPadding = 6
	clientGetMixFormat      = 8
	clientStart             = 10
	clientStop              = 11
	clientSetEventHandle    = 13
	clientGetService        = 14
	// IAudioRenderClient
	renderGetBuffer     = 3
	renderReleaseBuffer = 4
	// IAudioCaptureClient
	captureGetBuffer         = 3
	captureReleaseBuffer     = 4
	captureGetNextPacketSize = 5
)

const (
	shareModeShared = 0

	streamFlagsLoopback      = 0x00020000
	streamFlagsEventCallback = 0x00040000
	// AUTOCONVERTPCM with SRC_DEFAULT_QUALITY lets a shared-mode stream use
	// float32 even if the mix format differs. The mix rate and channel
	// count are always requested, so normally nothing is converted.
	streamFlagsAutoConvertPCM    = 0x80000000
	streamFlagsSrcDefaultQuality = 0x08000000

	bufferFlagsSilent = 0x2

	waitTimeout = 0x102
)

// audioStream is an initialized shared-mode IAudioClient plus its render or
// capture service, exchanging interleaved float32.
//
// The out-parameters used by per-period calls are fields of this always
// heap-allocated struct, so the audio thread can pass their addresses
// without allocating.
type audioStream struct {
	client       comObject
	service      comObject
	event        syscall.Handle // signalled each device period; 0 if polled
	format       sona.Format
	// bufferFrames is the device buffer size. It is meaningless for
	// process loopback clients: their GetBufferSize succeeds but reports
	// garbage (values from 0 to over two billion were seen on build 22000).
	bufferFrames uint32

	padding  uint32
	data     *float32
	frames   uint32
	flags    uint32
	position uint64
	qpc      uint64
}

// openRenderStream opens dev for event-driven float32 playback at its mix
// rate and channel count, with a buffer of roughly bufferDuration.
func openRenderStream(dev comObject, bufferDuration time.Duration) (*audioStream, error) {
	return openStream(dev, iidIAudioRenderClient, streamFlagsEventCallback, bufferDuration)
}

// openLoopbackStream opens a render device for loopback capture of what it
// is playing. It is polled rather than event-driven.
func openLoopbackStream(dev comObject, bufferDuration time.Duration) (*audioStream, error) {
	return openStream(dev, iidIAudioCaptureClient, streamFlagsLoopback, bufferDuration)
}

func openStream(dev comObject, serviceIID guid, flags uint32, bufferDuration time.Duration) (*audioStream, error) {
	client, err := activateAudioClient(dev)
	if err != nil {
		return nil, err
	}
	mix, err := mixFormat(client)
	if err != nil {
		release(client)
		return nil, err
	}
	format := sona.Format{SampleRate: int(mix.SamplesPerSec), Channels: int(mix.Channels)}
	return initStream(client, format, mix.ChannelMask, serviceIID, flags, bufferDuration)
}

// initStream initializes client for float32 in format and gets its render
// or capture service. It takes ownership of client, releasing it on error.
func initStream(client comObject, format sona.Format, channelMask uint32, serviceIID guid, flags uint32, bufferDuration time.Duration) (_ *audioStream, err error) {
	s := &audioStream{client: client, format: format}
	defer func() {
		if err != nil {
			s.close()
		}
	}()
	wfx := float32Format(format.SampleRate, format.Channels, channelMask)

	hns := uintptr(bufferDuration / 100) // REFERENCE_TIME is in 100 ns units
	flags |= streamFlagsAutoConvertPCM | streamFlagsSrcDefaultQuality
	if err = check("IAudioClient.Initialize", comCall(s.client, clientInitialize,
		shareModeShared, uintptr(flags), hns, 0, uintptr(unsafe.Pointer(&wfx)), 0)); err != nil {
		return nil, err
	}
	if err = check("IAudioClient.GetBufferSize", comCall(s.client, clientGetBufferSize, uintptr(unsafe.Pointer(&s.bufferFrames)))); err != nil {
		return nil, err
	}
	if flags&streamFlagsEventCallback != 0 {
		h, _, callErr := procCreateEventW.Call(0, 0, 0, 0)
		if h == 0 {
			return nil, fmt.Errorf("wasapi: CreateEvent: %w", callErr)
		}
		s.event = syscall.Handle(h)
		if err = check("IAudioClient.SetEventHandle", comCall(s.client, clientSetEventHandle, h)); err != nil {
			return nil, err
		}
	}
	if err = check("IAudioClient.GetService", comCall(s.client, clientGetService,
		uintptr(unsafe.Pointer(&serviceIID)), uintptr(unsafe.Pointer(&s.service)))); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *audioStream) start() error {
	return check("IAudioClient.Start", comCall(s.client, clientStart))
}

// close stops the stream and releases everything it holds. It is safe on a
// partially opened stream.
func (s *audioStream) close() {
	if s.client != nil {
		comCall(s.client, clientStop)
	}
	release(s.service)
	release(s.client)
	if s.event != 0 {
		syscall.CloseHandle(s.event)
	}
	*s = audioStream{}
}

// wake signals the stream's event, used to unblock a render loop that is
// waiting for the device.
func (s *audioStream) wake() {
	if s.event != 0 {
		procSetEvent.Call(uintptr(s.event))
	}
}

// writable returns how many frames can be written without blocking.
func (s *audioStream) writable() (int, error) {
	hr, _, _ := syscall.SyscallN(method(s.client, clientGetCurrentPadding), uintptr(s.client), uintptr(unsafe.Pointer(&s.padding)))
	if err := check("IAudioClient.GetCurrentPadding", hr); err != nil {
		return 0, err
	}
	return int(s.bufferFrames - s.padding), nil
}

// renderBuffer returns the device buffer for the next frames frames. It
// must be followed by releaseRender.
func (s *audioStream) renderBuffer(frames int) ([]float32, error) {
	hr, _, _ := syscall.SyscallN(method(s.service, renderGetBuffer), uintptr(s.service), uintptr(frames), uintptr(unsafe.Pointer(&s.data)))
	if err := check("IAudioRenderClient.GetBuffer", hr); err != nil {
		return nil, err
	}
	return unsafe.Slice(s.data, frames*s.format.Channels), nil
}

func (s *audioStream) releaseRender(frames int, silent bool) error {
	var flags uintptr
	if silent {
		flags = bufferFlagsSilent
	}
	hr, _, _ := syscall.SyscallN(method(s.service, renderReleaseBuffer), uintptr(s.service), uintptr(frames), flags)
	return check("IAudioRenderClient.ReleaseBuffer", hr)
}

// nextPacket returns the size of the next captured packet in frames, or 0
// if none is ready.
func (s *audioStream) nextPacket() (int, error) {
	hr, _, _ := syscall.SyscallN(method(s.service, captureGetNextPacketSize), uintptr(s.service), uintptr(unsafe.Pointer(&s.frames)))
	if err := check("IAudioCaptureClient.GetNextPacketSize", hr); err != nil {
		return 0, err
	}
	return int(s.frames), nil
}

// captureBuffer returns the next captured packet. When silent is true the
// buffer contents must be treated as zeros. It must be followed by
// releaseCapture.
func (s *audioStream) captureBuffer() (samples []float32, silent bool, err error) {
	hr, _, _ := syscall.SyscallN(method(s.service, captureGetBuffer), uintptr(s.service),
		uintptr(unsafe.Pointer(&s.data)), uintptr(unsafe.Pointer(&s.frames)), uintptr(unsafe.Pointer(&s.flags)),
		uintptr(unsafe.Pointer(&s.position)), uintptr(unsafe.Pointer(&s.qpc)))
	if err := check("IAudioCaptureClient.GetBuffer", hr); err != nil {
		return nil, false, err
	}
	return unsafe.Slice(s.data, int(s.frames)*s.format.Channels), s.flags&bufferFlagsSilent != 0, nil
}

func (s *audioStream) releaseCapture(frames int) error {
	hr, _, _ := syscall.SyscallN(method(s.service, captureReleaseBuffer), uintptr(s.service), uintptr(frames))
	return check("IAudioCaptureClient.ReleaseBuffer", hr)
}

// enterProAudio registers the calling thread with the Multimedia Class
// Scheduler Service so Windows boosts its priority while it renders. It is
// best effort: without MMCSS audio still plays, with more risk of glitches
// under load. The returned function reverts the registration.
func enterProAudio() (revert func()) {
	task, _ := syscall.UTF16PtrFromString("Pro Audio")
	var index uint32
	h, _, _ := procAvSetMmThreadCharacteristicsW.Call(uintptr(unsafe.Pointer(task)), uintptr(unsafe.Pointer(&index)))
	if h == 0 {
		return func() {}
	}
	return func() { procAvRevertMmThreadCharacteristics.Call(h) }
}
