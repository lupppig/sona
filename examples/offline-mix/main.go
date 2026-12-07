// Command offline-mix walks through Sona's routing model without any audio
// hardware. It is a simulation: the streams are synthetic tones and the two
// "devices" are WAV files rendered faster than real time.
//
// Timeline (seconds):
//
//	0   "music" (440 Hz) plays on headphones, "browser" (660 Hz) on speakers
//	2   music volume drops to 50%
//	3   browser is muted
//	4   headphones are unplugged; the music route is kept but goes silent
//	5   headphones are plugged back in; music resumes there automatically
//	6   end
//
// Usage:
//
//	go run ./examples/offline-mix -out /tmp/sona-demo
package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"

	"github.com/lupppig/sona"
)

const (
	sampleRate = 48000
	blockSize  = 256
	seconds    = 6
)

func main() {
	outDir := flag.String("out", ".", "directory for speakers.wav and headphones.wav")
	flag.Parse()
	if err := run(*outDir); err != nil {
		log.Fatal(err)
	}
}

func run(outDir string) error {
	format := sona.Format{SampleRate: sampleRate, Channels: 2}

	engine, err := sona.New(sona.Config{})
	if err != nil {
		return err
	}
	defer engine.Close()

	events, stopEvents := engine.Subscribe(32)
	defer stopEvents()

	speakers, err := engine.AddOutput(sona.OutputConfig{ID: "speakers", Name: "Laptop speakers", Format: format})
	if err != nil {
		return err
	}
	headphones, err := engine.AddOutput(sona.OutputConfig{ID: "headphones", Name: "Bluetooth headphones", Format: format})
	if err != nil {
		return err
	}

	music, err := engine.OpenStream(sona.StreamConfig{Name: "music", Format: format})
	if err != nil {
		return err
	}
	browser, err := engine.OpenStream(sona.StreamConfig{Name: "browser", Format: format})
	if err != nil {
		return err
	}
	if err := music.SetOutputs("headphones"); err != nil {
		return err
	}
	if err := browser.SetOutputs("speakers"); err != nil {
		return err
	}

	musicTone := tone{freq: 440, amp: 0.4}
	browserTone := tone{freq: 660, amp: 0.4}
	in := make([]float32, blockSize*format.Channels)
	out := make([]float32, blockSize*format.Channels)
	var speakersPCM, headphonesPCM []float32

	totalBlocks := seconds * sampleRate / blockSize
	for b := 0; b < totalBlocks; b++ {
		at := float64(b*blockSize) / sampleRate
		switch {
		case crossed(at, 2):
			if err := music.SetVolume(0.5); err != nil {
				return err
			}
		case crossed(at, 3):
			browser.SetMuted(true)
		case crossed(at, 4):
			if err := headphones.Close(); err != nil {
				return err
			}
		case crossed(at, 5):
			if headphones, err = engine.AddOutput(sona.OutputConfig{ID: "headphones", Name: "Bluetooth headphones", Format: format}); err != nil {
				return err
			}
		}

		musicTone.fill(in, format.Channels)
		if err := music.Write(in); err != nil {
			return err
		}
		browserTone.fill(in, format.Channels)
		if err := browser.Write(in); err != nil {
			return err
		}

		speakers.Render(out)
		speakersPCM = append(speakersPCM, out...)
		// A closed output renders silence, which stands in for the
		// unplugged device in the recording.
		headphones.Render(out)
		headphonesPCM = append(headphonesPCM, out...)
	}

	for name, pcm := range map[string][]float32{"speakers.wav": speakersPCM, "headphones.wav": headphonesPCM} {
		path := filepath.Join(outDir, name)
		if err := writeWAV(path, format, pcm); err != nil {
			return err
		}
		fmt.Println("wrote", path)
	}

	stopEvents()
	fmt.Println("\nevents:")
	for ev := range events {
		fmt.Printf("  %-15v stream=%d device=%q\n", ev.Kind, ev.Stream, ev.Device)
	}
	fmt.Println("\nstats:")
	st := engine.Stats()
	for _, s := range st.Streams {
		fmt.Printf("  stream %d %-8q volume=%.2f muted=%v written=%d frames\n", s.ID, s.Name, s.Volume, s.Muted, s.FramesWritten)
		for _, r := range s.Routes {
			fmt.Printf("    -> %-10s connected=%v overrun=%d underrun=%d buffered=%d\n",
				r.Device, r.Connected, r.OverrunFrames, r.UnderrunFrames, r.BufferedFrames)
		}
	}
	return nil
}

// crossed reports whether the block starting at t is the first one at or
// after the event time.
func crossed(t, event float64) bool {
	return t >= event && t-event < float64(blockSize)/sampleRate
}

type tone struct {
	freq, amp float64
	phase     float64
}

func (t *tone) fill(buf []float32, channels int) {
	step := 2 * math.Pi * t.freq / sampleRate
	for i := 0; i < len(buf); i += channels {
		v := float32(t.amp * math.Sin(t.phase))
		for c := 0; c < channels; c++ {
			buf[i+c] = v
		}
		t.phase = math.Mod(t.phase+step, 2*math.Pi)
	}
}

// writeWAV writes 16-bit PCM, which every player understands.
func writeWAV(path string, f sona.Format, samples []float32) (err error) {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := file.Close(); err == nil {
			err = cerr
		}
	}()
	w := bufio.NewWriter(file)

	dataSize := uint32(len(samples) * 2)
	blockAlign := uint16(f.Channels * 2)
	header := []any{
		[4]byte{'R', 'I', 'F', 'F'}, 36 + dataSize, [4]byte{'W', 'A', 'V', 'E'},
		[4]byte{'f', 'm', 't', ' '}, uint32(16), uint16(1), uint16(f.Channels),
		uint32(f.SampleRate), uint32(f.SampleRate) * uint32(blockAlign), blockAlign, uint16(16),
		[4]byte{'d', 'a', 't', 'a'}, dataSize,
	}
	for _, v := range header {
		if err := binary.Write(w, binary.LittleEndian, v); err != nil {
			return err
		}
	}
	pcm := make([]int16, len(samples))
	for i, s := range samples {
		pcm[i] = int16(math.Round(float64(s) * 32767))
	}
	if err := binary.Write(w, binary.LittleEndian, pcm); err != nil {
		return err
	}
	return w.Flush()
}
