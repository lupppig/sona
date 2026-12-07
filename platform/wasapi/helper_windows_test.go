//go:build windows && (amd64 || arm64)

package wasapi

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/lupppig/sona"
)

// toneHelperEnv makes the test binary act as a separate process that plays
// a tone on the default device, giving the capture tests an application to
// discover and capture. Its value is the tone frequency in Hz.
const toneHelperEnv = "SONA_TONE_HELPER"

// defaultToneHelperEnv selects a variant of the helper that behaves like a
// typical application, such as a Chromium-based one: it plays straight to
// whatever device Windows gives it as the default, without Sona, and
// reopens its stream when Windows invalidates it or reports that its
// default device changed.
const defaultToneHelperEnv = "SONA_TONE_HELPER_DEFAULT"

const helperAmplitude = 0.1

func TestMain(m *testing.M) {
	if f := os.Getenv(toneHelperEnv); f != "" {
		play := playTone
		if os.Getenv(defaultToneHelperEnv) != "" {
			play = playDefaultTone
		}
		if err := play(f); err != nil {
			fmt.Fprintln(os.Stderr, "tone helper:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// playTone plays a sine on the default device until stdin is closed. It
// prints "ready" once the tone is playing.
func playTone(freqArg string) error {
	freq, err := strconv.ParseFloat(freqArg, 64)
	if err != nil {
		return err
	}
	engine, err := sona.New(sona.Config{})
	if err != nil {
		return err
	}
	defer engine.Close()
	backend, err := Start(engine, Options{})
	if err != nil {
		return err
	}
	defer backend.Close()
	var dev Device
	for _, d := range backend.Devices() {
		if d.Default {
			dev = d
		}
	}
	if dev.ID == "" {
		return errors.New("no default output device")
	}
	stream, err := engine.OpenStream(sona.StreamConfig{Name: "tone", Format: dev.Format, TargetLatency: 30 * time.Millisecond})
	if err != nil {
		return err
	}
	if err := stream.SetOutputs(dev.ID); err != nil {
		return err
	}
	rate := float64(dev.Format.SampleRate)
	stop := startProducer(stream, func(n int) float32 {
		return float32(helperAmplitude * math.Sin(2*math.Pi*freq*float64(n)/rate))
	})
	defer stop()
	time.Sleep(200 * time.Millisecond) // past prebuffering and fade-in
	fmt.Println("ready")
	_, err = io.Copy(io.Discard, os.Stdin) // returns when the parent closes stdin or exits
	return err
}

// playDefaultTone waits for a line on stdin, then plays a sine on the
// default multimedia device until stdin is closed. It prints "waiting"
// when it has started and "ready" once the tone is playing.
//
// Between the two, the parent can set preferences keyed by its process ID
// that should apply when it opens the default device.
func playDefaultTone(freqArg string) error {
	freq, err := strconv.ParseFloat(freqArg, 64)
	if err != nil {
		return err
	}
	in := bufio.NewReader(os.Stdin)
	fmt.Println("waiting")
	if _, err := in.ReadString('\n'); err != nil {
		return err
	}
	var stop atomic.Bool
	go func() {
		io.Copy(io.Discard, in)
		stop.Store(true)
	}()

	leave, err := enterMTA()
	if err != nil {
		return err
	}
	defer leave()
	phase, announced := 0.0, false
	for !stop.Load() {
		err := playOnDefault(freq, &phase, &stop, func() {
			if !announced {
				fmt.Println("ready")
				announced = true
			}
		})
		switch {
		case errors.Is(err, errDefaultChanged):
			fmt.Fprintln(os.Stderr, "tone helper: default device changed, reopening")
		case isHRESULT(err, audclntEDeviceInvalidated):
			fmt.Fprintln(os.Stderr, "tone helper: stream invalidated, reopening")
		default:
			return err
		}
	}
	return nil
}

var errDefaultChanged = errors.New("default device changed")

func playOnDefault(freq float64, phase *float64, stop *atomic.Bool, started func()) error {
	en, err := newEnumerator()
	if err != nil {
		return err
	}
	defer release(en)
	defaultDevice := func() (comObject, sona.DeviceID, error) {
		var dev comObject
		if err := check("GetDefaultAudioEndpoint", comCall(en, enumGetDefaultAudioEndpoint, eRender, eMultimedia, uintptr(unsafe.Pointer(&dev)))); err != nil {
			return nil, "", err
		}
		id, err := deviceID(dev)
		return dev, id, err
	}
	dev, opened, err := defaultDevice()
	if err != nil {
		return err
	}
	defer release(dev)
	s, err := openRenderStream(dev, 40*time.Millisecond)
	if err != nil {
		return err
	}
	defer s.close()

	var changed atomic.Bool
	client := newNotificationClient(func() {
		changed.Store(true)
		s.wake()
	})
	if err := registerNotifications(en, client); err != nil {
		client.forget()
		return err
	}
	defer func() {
		unregisterNotifications(en, client)
		client.forget()
	}()
	if err := fillSilence(s); err != nil {
		return err
	}
	if err := s.start(); err != nil {
		return err
	}
	started()
	step := 2 * math.Pi * freq / float64(s.format.SampleRate)
	for !stop.Load() {
		if ev, _ := syscall.WaitForSingleObject(s.event, 2000); ev == waitTimeout {
			continue
		}
		if changed.Swap(false) {
			dev, id, err := defaultDevice()
			if err != nil {
				return err
			}
			release(dev)
			if id != opened {
				return errDefaultChanged
			}
		}
		n, err := s.writable()
		if err != nil {
			return err
		}
		buf, err := s.renderBuffer(n)
		if err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			v := float32(helperAmplitude * math.Sin(*phase))
			*phase += step
			for c := 0; c < s.format.Channels; c++ {
				buf[i*s.format.Channels+c] = v
			}
		}
		if err := s.releaseRender(n, false); err != nil {
			return err
		}
	}
	return nil
}

// toneProcess is a running tone helper.
type toneProcess struct {
	*exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Reader
}

// startToneProcess starts the tone helper and returns it once it is
// playing. It is killed when the test ends.
func startToneProcess(t *testing.T, freq float64) *exec.Cmd {
	t.Helper()
	p := spawnToneProcess(t, freq, false)
	p.expect(t, "ready")
	return p.Cmd
}

// startDefaultToneProcess starts the default-device helper. It is waiting:
// call play to make it open the default device.
func startDefaultToneProcess(t *testing.T, freq float64) *toneProcess {
	t.Helper()
	p := spawnToneProcess(t, freq, true)
	p.expect(t, "waiting")
	return p
}

func (p *toneProcess) play(t *testing.T) {
	t.Helper()
	if _, err := io.WriteString(p.stdin, "play\n"); err != nil {
		t.Fatal(err)
	}
	p.expect(t, "ready")
}

func (p *toneProcess) expect(t *testing.T, want string) {
	t.Helper()
	line, err := p.out.ReadString('\n')
	if strings.TrimSpace(line) != want {
		t.Fatalf("tone helper: got %q (%v), want %q", line, err, want)
	}
}

func spawnToneProcess(t *testing.T, freq float64, onDefault bool) *toneProcess {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%g", toneHelperEnv, freq))
	if onDefault {
		cmd.Env = append(cmd.Env, defaultToneHelperEnv+"=1")
	}
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	return &toneProcess{Cmd: cmd, stdin: stdin, out: bufio.NewReader(out)}
}
