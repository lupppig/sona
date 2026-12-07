//go:build windows && (amd64 || arm64)

package wasapi

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/lupppig/sona"
)

// otherDevice returns an active output that is not the default, so moving
// an application there is observable.
func otherDevice(t *testing.T) Device {
	t.Helper()
	devices, err := OutputDevices()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		if !d.Default {
			return d
		}
	}
	t.Skip("needs a second active output device")
	return Device{}
}

// withAppOutputCleared removes the app output preference of this test
// binary now and when the test ends. Windows keys the preference by
// executable and keeps it, so a leftover would affect later runs.
//
// It clears it through the test process itself, which shares the helper's
// executable and, having enumerated devices, counts as having used audio.
// That way cleanup works whether or not a helper is still running.
func withAppOutputCleared(t *testing.T) {
	t.Helper()
	self := uint32(os.Getpid())
	if err := SetAppOutput(self, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := SetAppOutput(self, ""); err != nil {
			t.Errorf("clearing app output: %v", err)
		}
	})
}

// meanToneLevel loopback-captures device id and returns the mean level of
// the tone at freq in it. Loopback delivers nothing from a device nobody
// is playing on, which counts as silence.
func meanToneLevel(t *testing.T, id sona.DeviceID, freq float64) float64 {
	t.Helper()
	rec, f := captureLoopback(t, id, 600*time.Millisecond)
	levels := toneLevel(rec, f, freq)
	if len(levels) == 0 {
		return 0
	}
	sum := 0.0
	for _, l := range levels {
		sum += l
	}
	return sum / float64(len(levels))
}

// absentFreq is the tone frequency of tests that check a tone is absent
// from a device. Those tests listen to the device's whole output, which
// includes anything else playing there, such as music the tests can't
// stop. Musical notes (440, 523 Hz…) can measure 0.03 in music; this
// frequency is high and falls between G7 and G♯7, where music measured
// below 0.003.
const absentFreq = 3271.0

// requireQuietAt skips the test if device id already plays enough at freq
// to hide whether the helper's tone is absent.
func requireQuietAt(t *testing.T, d Device, freq float64) {
	t.Helper()
	if l := meanToneLevel(t, d.ID, freq); l > helperAmplitude/40 {
		t.Skipf("%s is playing other audio measuring %.4f at %.0f Hz, too loud to tell "+
			"whether the test tone is absent; stop playback there and rerun", d.Name, l, freq)
	}
}

// TestAppOutputRoundTrip sets a preference through one process and checks
// it reads back, including through another process of the same executable.
func TestAppOutputRoundTrip(t *testing.T) {
	requireHardware(t)
	other := otherDevice(t)
	withAppOutputCleared(t)
	helper := startDefaultToneProcess(t, 440)
	helper.play(t)
	pid, self := uint32(helper.Process.Pid), uint32(os.Getpid())

	if id, err := AppOutput(pid); err != nil || id != "" {
		t.Fatalf("AppOutput before setting = %q, %v; want none", id, err)
	}
	if err := SetAppOutput(pid, other.ID); err != nil {
		t.Fatal(err)
	}
	if id, err := AppOutput(pid); err != nil || id != other.ID {
		t.Fatalf("AppOutput = %q, %v; want %q", id, err, other.ID)
	}
	if id, err := AppOutput(self); err != nil || id != other.ID {
		t.Fatalf("AppOutput of another process of the executable = %q, %v; want %q", id, err, other.ID)
	}
	if err := SetAppOutput(self, ""); err != nil {
		t.Fatal(err)
	}
	if id, err := AppOutput(pid); err != nil || id != "" {
		t.Fatalf("AppOutput after clearing = %q, %v; want none", id, err)
	}
}

// TestAppOutputRefusesSilentProcess pins that Windows rejects processes
// that have not used audio, which SetAppOutput's documentation relies on.
func TestAppOutputRefusesSilentProcess(t *testing.T) {
	requireHardware(t)
	other := otherDevice(t)
	withAppOutputCleared(t)
	helper := startDefaultToneProcess(t, 440) // started, not playing
	if err := SetAppOutput(uint32(helper.Process.Pid), other.ID); !isHRESULT(err, eInvalidArg) {
		t.Fatalf("SetAppOutput for a process without audio = %v, want E_INVALIDARG", err)
	}
}

// TestAppOutputMovesNewStream checks the case of an application restarting:
// a preference set through one process applies when a new process of the
// same executable opens the default device. Its audio must play on the
// chosen device and not on the default one.
func TestAppOutputMovesNewStream(t *testing.T) {
	requireHardware(t)
	def, other := defaultDevice(t), otherDevice(t)
	withAppOutputCleared(t)
	first := startDefaultToneProcess(t, 440)
	first.play(t)
	if err := SetAppOutput(uint32(first.Process.Pid), other.ID); err != nil {
		t.Fatal(err)
	}
	first.Process.Kill()

	const freq = absentFreq
	requireQuietAt(t, def, freq)
	helper := startDefaultToneProcess(t, freq)
	helper.play(t)
	time.Sleep(200 * time.Millisecond)

	sessions, err := Sessions()
	if err != nil {
		t.Fatal(err)
	}
	var on []string
	for _, s := range sessions {
		if s.ProcessID == uint32(helper.Process.Pid) && s.Active {
			on = append(on, string(s.Device))
		}
	}
	if !slices.Equal(on, []string{string(other.ID)}) {
		t.Errorf("helper's active sessions are on %q, want only %q", on, other.ID)
	}
	onOther, onDefault := meanToneLevel(t, other.ID, freq), meanToneLevel(t, def.ID, freq)
	t.Logf("tone level on %s: %.4f, on default %s: %.4f", other.Name, onOther, def.Name, onDefault)
	if onOther < helperAmplitude*0.8 {
		t.Errorf("tone level on the chosen device %.4f, want about %.2f", onOther, helperAmplitude)
	}
	if onDefault > helperAmplitude/20 {
		t.Errorf("tone still on the default device at %.4f", onDefault)
	}
}

// TestAppOutputMovesPlayingStream sets a preference while the application
// is already playing on the default device. Windows doesn't move the
// stream itself, but it tells the process its default device changed
// (IMMNotificationClient.OnDefaultDeviceChanged). The helper reopens its
// stream then, as typical applications do, and its audio moves.
func TestAppOutputMovesPlayingStream(t *testing.T) {
	requireHardware(t)
	def, other := defaultDevice(t), otherDevice(t)
	withAppOutputCleared(t)
	const freq = absentFreq
	requireQuietAt(t, def, freq)
	helper := startDefaultToneProcess(t, freq)
	helper.play(t)
	time.Sleep(200 * time.Millisecond)
	if l := meanToneLevel(t, def.ID, freq); l < helperAmplitude*0.8 {
		t.Fatalf("tone level on the default device before moving %.4f", l)
	}

	if err := SetAppOutput(uint32(helper.Process.Pid), other.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	onOther, onDefault := meanToneLevel(t, other.ID, freq), meanToneLevel(t, def.ID, freq)
	t.Logf("after moving: tone level on %s: %.4f, on default %s: %.4f", other.Name, onOther, def.Name, onDefault)
	if onOther < helperAmplitude*0.8 {
		t.Errorf("tone level on the chosen device %.4f, want about %.2f", onOther, helperAmplitude)
	}
	if onDefault > helperAmplitude/20 {
		t.Errorf("tone still on the default device at %.4f", onDefault)
	}
}
