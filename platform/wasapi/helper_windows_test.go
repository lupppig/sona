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
	"testing"
	"time"

	"github.com/lupppig/sona"
)

// toneHelperEnv makes the test binary act as a separate process that plays
// a tone on the default device, giving the capture tests an application to
// discover and capture. Its value is the tone frequency in Hz.
const toneHelperEnv = "SONA_TONE_HELPER"

const helperAmplitude = 0.1

func TestMain(m *testing.M) {
	if f := os.Getenv(toneHelperEnv); f != "" {
		if err := playTone(f); err != nil {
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

// startToneProcess starts the tone helper and returns it once it is
// playing. It is killed when the test ends.
func startToneProcess(t *testing.T, freq float64) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^$")
	cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%g", toneHelperEnv, freq))
	cmd.Stderr = os.Stderr
	if _, err := cmd.StdinPipe(); err != nil {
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
	line, err := bufio.NewReader(out).ReadString('\n')
	if strings.TrimSpace(line) != "ready" {
		t.Fatalf("tone helper did not start: %q, %v", line, err)
	}
	return cmd
}
