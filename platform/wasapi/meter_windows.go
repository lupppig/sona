//go:build windows && (amd64 || arm64)

package wasapi

import (
	"sync"
	"time"
	"unsafe"

	"github.com/lupppig/sona"
)

var iidIAudioMeterInformation = mustGUID("C02216F6-8C67-4B5B-9D00-D008E73E0064")

// Vtable indices.
const (
	// IAudioMeterInformation
	meterGetPeakValue = 3
)

// MeterRescanInterval is how often Meters re-enumerates devices and
// sessions, so that new applications and devices get a level.
const MeterRescanInterval = time.Second

// Meters reads the peak levels of output devices and application audio
// sessions, as the Windows volume mixer shows them. It is meant to be
// polled at display rate: Read only queries meters it already holds, and
// re-enumerates devices and sessions at most every MeterRescanInterval, or
// sooner after a meter fails.
//
// A Meters owns a goroutine locked to an OS thread in the multithreaded
// COM apartment, which keeps its COM objects valid and makes every COM
// call. Its methods are safe for concurrent use.
type Meters struct {
	mu     sync.Mutex // serializes callers and guards closed
	closed bool
	calls  chan func()
	exited chan struct{}

	// Owned by the worker goroutine.
	en       comObject
	devices  []deviceMeter
	sessions []sessionMeter
	scanned  time.Time
	stale    bool
}

type deviceMeter struct {
	id    sona.DeviceID
	meter comObject
}

type sessionMeter struct {
	pid   uint32
	key   string // appKey of the executable, "" if unknown
	meter comObject
}

// Levels are peak levels read at one moment, each linear in [0, 1]. A
// device, application or process without a level reads 0.
type Levels struct {
	devices   map[sona.DeviceID]float32
	apps      map[string]float32 // key: appKey(executable)
	processes map[uint32]float32
}

// Device returns the peak level of the output device with the given ID:
// the mix of everything playing on it.
func (l Levels) Device(id sona.DeviceID) float32 { return l.devices[id] }

// App returns the peak level of an application, keyed like App.Executable
// (case-insensitively): the highest peak of its processes' sessions on
// every device.
func (l Levels) App(executable string) float32 { return l.apps[appKey(executable)] }

// Process returns the highest peak level of process pid's sessions.
func (l Levels) Process(pid uint32) float32 { return l.processes[pid] }

// NewMeters starts reading levels. Call Close when done with it.
func NewMeters() (*Meters, error) {
	m := &Meters{calls: make(chan func()), exited: make(chan struct{})}
	started := make(chan error, 1)
	go m.run(started)
	if err := <-started; err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Meters) run(started chan<- error) {
	defer close(m.exited)
	leave, err := enterMTA()
	if err != nil {
		started <- err
		return
	}
	defer leave()
	en, err := newEnumerator()
	if err != nil {
		started <- err
		return
	}
	m.en = en
	defer func() {
		m.releaseMeters()
		release(en)
	}()
	started <- nil
	for fn := range m.calls {
		fn()
	}
}

// Read returns the current peak levels. It fails only if devices or
// sessions can't be enumerated; a meter that fails (for example because
// its device was removed) reads 0 and causes a rescan on the next Read.
func (m *Meters) Read() (Levels, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Levels{}, sona.ErrClosed
	}
	var l Levels
	var err error
	done := make(chan struct{})
	m.calls <- func() {
		l, err = m.read()
		close(done)
	}
	<-done
	return l, err
}

// Close releases the meters. Read fails with sona.ErrClosed afterwards.
func (m *Meters) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	close(m.calls)
	m.mu.Unlock()
	<-m.exited
	return nil
}

// read runs on the worker goroutine.
func (m *Meters) read() (Levels, error) {
	if m.stale || time.Since(m.scanned) >= MeterRescanInterval {
		if err := m.scan(); err != nil {
			return Levels{}, err
		}
	}
	l := Levels{
		devices:   make(map[sona.DeviceID]float32, len(m.devices)),
		apps:      make(map[string]float32),
		processes: make(map[uint32]float32, len(m.sessions)),
	}
	for _, d := range m.devices {
		l.devices[d.id] = m.peak(d.meter)
	}
	for _, s := range m.sessions {
		p := m.peak(s.meter)
		l.processes[s.pid] = max(l.processes[s.pid], p)
		if s.key != "" {
			l.apps[s.key] = max(l.apps[s.key], p)
		}
	}
	return l, nil
}

// peak calls IAudioMeterInformation::GetPeakValue. A failure reads as
// silence and marks the meters for a rescan.
func (m *Meters) peak(meter comObject) float32 {
	var p float32
	if err := check("IAudioMeterInformation.GetPeakValue", comCall(meter, meterGetPeakValue, uintptr(unsafe.Pointer(&p)))); err != nil {
		m.stale = true
		return 0
	}
	return p
}

// scan replaces the held meters with those of the current active output
// devices and their sessions.
func (m *Meters) scan() error {
	m.releaseMeters()
	err := eachActiveOutput(m.en, func(dev comObject) error {
		id, err := deviceID(dev)
		if err != nil {
			return err
		}
		meter, err := activate(dev, &iidIAudioMeterInformation)
		if err != nil {
			return err
		}
		m.devices = append(m.devices, deviceMeter{id: id, meter: meter})
		return nil
	})
	if err == nil {
		err = eachSession(m.en, func(_ sona.DeviceID, ctl comObject) error {
			pid, ok, err := meteredSession(ctl)
			if err != nil || !ok {
				return err
			}
			meter, err := queryInterface(ctl, &iidIAudioMeterInformation)
			if err != nil {
				return err
			}
			s := sessionMeter{pid: pid, meter: meter}
			if exe := processImage(pid); exe != "" {
				s.key = appKey(exe)
			}
			m.sessions = append(m.sessions, s)
			return nil
		})
	}
	if err != nil {
		m.releaseMeters()
		m.stale = true
		return err
	}
	m.scanned = time.Now()
	m.stale = false
	return nil
}

// meteredSession reports the owning process of a session Sessions would
// list, and ok == false for the system sounds session and expired ones.
func meteredSession(ctl2 comObject) (pid uint32, ok bool, err error) {
	if hr := comCall(ctl2, sessIsSystemSoundsSession); hr == 0 {
		return 0, false, nil
	}
	var state int32
	if err := check("IAudioSessionControl.GetState", comCall(ctl2, sessGetState, uintptr(unsafe.Pointer(&state)))); err != nil {
		return 0, false, err
	}
	if state == audioSessionStateExpired {
		return 0, false, nil
	}
	if err := check("IAudioSessionControl2.GetProcessId", comCall(ctl2, sessGetProcessID, uintptr(unsafe.Pointer(&pid)))); err != nil {
		return 0, false, err
	}
	return pid, true, nil
}

func (m *Meters) releaseMeters() {
	for _, d := range m.devices {
		release(d.meter)
	}
	for _, s := range m.sessions {
		release(s.meter)
	}
	m.devices, m.sessions = m.devices[:0], m.sessions[:0]
}
