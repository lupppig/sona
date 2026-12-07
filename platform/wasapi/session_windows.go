//go:build windows && (amd64 || arm64)

package wasapi

import (
	"syscall"
	"unsafe"

	"github.com/lupppig/sona"
)

var (
	iidIAudioSessionManager2 = mustGUID("77AA99A0-1BD6-484F-8BC7-2C654C9A9B6F")
	iidIAudioSessionControl2 = mustGUID("BFB7FF88-7239-4FC9-8FA2-07C950BE9C6D")

	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
)

// Vtable indices.
const (
	// IAudioSessionManager2
	sessMgrGetSessionEnumerator = 5
	// IAudioSessionEnumerator
	sessEnumGetCount   = 3
	sessEnumGetSession = 4
	// IAudioSessionControl2
	sessGetState              = 3
	sessGetDisplayName        = 4
	sessGetProcessID          = 14
	sessIsSystemSoundsSession = 15
)

const (
	audioSessionStateActive  = 1
	audioSessionStateExpired = 2

	processQueryLimitedInformation = 0x1000
	maxLongPath                    = 32768 // UTF-16 units, including the terminator
)

// Session is one application's audio session on one output device. An
// application playing on several devices has a session on each.
type Session struct {
	// ProcessID is the process that owns the session. Pass it to
	// CaptureProcess to capture the application's audio.
	ProcessID uint32
	// Executable is the full path of the process image, or "" if Windows
	// won't reveal it to this process (some protected processes).
	Executable string
	// DisplayName is the name the application gave its session. Most
	// applications leave it empty; Executable is usually more useful.
	DisplayName string
	// Device is the output endpoint the session plays on.
	Device sona.DeviceID
	// Active reports whether the session has a stream running. Inactive
	// sessions belong to applications that have played audio and may again.
	Active bool
}

// Sessions returns the application audio sessions on active output
// devices. It omits the system sounds session and expired sessions.
//
// Sessions of the calling process are included; compare ProcessID with
// os.Getpid to exclude them.
func Sessions() ([]Session, error) {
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

	var sessions []Session
	err = eachSession(en, func(device sona.DeviceID, ctl comObject) error {
		s, ok, err := describeSession(ctl)
		if ok {
			s.Device = device
			sessions = append(sessions, s)
		}
		return err
	})
	return sessions, err
}

// eachSession calls fn with the IAudioSessionControl2 of every audio
// session on every active output device. ctl is only valid during the
// call.
func eachSession(en comObject, fn func(device sona.DeviceID, ctl comObject) error) error {
	return eachActiveOutput(en, func(dev comObject) error {
		id, err := deviceID(dev)
		if err != nil {
			return err
		}
		mgr, err := activate(dev, &iidIAudioSessionManager2)
		if err != nil {
			return err
		}
		defer release(mgr)
		var sessions comObject
		if err := check("IAudioSessionManager2.GetSessionEnumerator", comCall(mgr, sessMgrGetSessionEnumerator, uintptr(unsafe.Pointer(&sessions)))); err != nil {
			return err
		}
		defer release(sessions)
		var count int32
		if err := check("IAudioSessionEnumerator.GetCount", comCall(sessions, sessEnumGetCount, uintptr(unsafe.Pointer(&count)))); err != nil {
			return err
		}
		for i := int32(0); i < count; i++ {
			var ctl comObject
			if err := check("IAudioSessionEnumerator.GetSession", comCall(sessions, sessEnumGetSession, uintptr(i), uintptr(unsafe.Pointer(&ctl)))); err != nil {
				return err
			}
			ctl2, err := queryInterface(ctl, &iidIAudioSessionControl2)
			release(ctl)
			if err != nil {
				return err
			}
			err = fn(id, ctl2)
			release(ctl2)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// describeSession reports ok == false for sessions Sessions omits.
func describeSession(ctl2 comObject) (s Session, ok bool, err error) {
	// IsSystemSoundsSession returns S_OK for the system sounds session and
	// S_FALSE otherwise.
	if hr := comCall(ctl2, sessIsSystemSoundsSession); hr == 0 {
		return Session{}, false, nil
	}
	var state int32
	if err := check("IAudioSessionControl.GetState", comCall(ctl2, sessGetState, uintptr(unsafe.Pointer(&state)))); err != nil {
		return Session{}, false, err
	}
	if state == audioSessionStateExpired {
		return Session{}, false, nil
	}
	// GetProcessId succeeds with AUDCLNT_S_NO_SINGLE_PROCESS for a session
	// shared by several processes; it then reports one of them.
	var pid uint32
	if err := check("IAudioSessionControl2.GetProcessId", comCall(ctl2, sessGetProcessID, uintptr(unsafe.Pointer(&pid)))); err != nil {
		return Session{}, false, err
	}
	var name *uint16
	if err := check("IAudioSessionControl.GetDisplayName", comCall(ctl2, sessGetDisplayName, uintptr(unsafe.Pointer(&name)))); err != nil {
		return Session{}, false, err
	}
	return Session{
		ProcessID:   pid,
		Executable:  processImage(pid),
		DisplayName: takeCoTaskString(name),
		Active:      state == audioSessionStateActive,
	}, true, nil
}

// processImage returns the full path of pid's executable, or "" if it
// can't be queried. That is not an error for discovery: the session is
// still capturable by process ID.
func processImage(pid uint32) string {
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint16, maxLongPath)
	size := uint32(len(buf))
	if r, _, _ := procQueryFullProcessImageNameW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:size])
}
