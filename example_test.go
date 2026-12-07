package sona_test

import (
	"errors"
	"fmt"

	"github.com/lupppig/sona"
)

// The basic flow: register an output, open a stream, route it, write audio
// on the producer side and pull mixed audio on the device side.
func Example() {
	engine, err := sona.New(sona.Config{})
	if err != nil {
		panic(err)
	}
	defer engine.Close()

	format := sona.Format{SampleRate: 48000, Channels: 2}

	// An output you drive yourself. Call Render from your audio callback.
	speakers, err := engine.AddOutput(sona.OutputConfig{ID: "speakers", Name: "Speakers", Format: format})
	if err != nil {
		panic(err)
	}

	player, err := engine.OpenStream(sona.StreamConfig{Name: "player", Format: format})
	if err != nil {
		panic(err)
	}
	if err := player.SetOutputs("speakers"); err != nil {
		panic(err)
	}
	if err := player.SetVolume(0.5); err != nil {
		panic(err)
	}

	// Producer: 256 stereo frames at a constant 0.8.
	samples := make([]float32, 256*2)
	for i := range samples {
		samples[i] = 0.8
	}
	if err := player.Write(samples); err != nil {
		panic(err)
	}

	// Device callback: the new route fades in over this block and ends at
	// full configured gain (0.8 * 0.5).
	out := make([]float32, 256*2)
	speakers.Render(out)
	fmt.Printf("last frame: %.2f %.2f\n", out[len(out)-2], out[len(out)-1])
	// Output: last frame: 0.40 0.40
}

// Routes are requests that survive device removal: when an output with the
// same ID returns, the stream plays on it again with its settings intact.
func ExampleOutput_Close() {
	engine, _ := sona.New(sona.Config{})
	defer engine.Close()
	format := sona.Format{SampleRate: 48000, Channels: 2}

	headphones, _ := engine.AddOutput(sona.OutputConfig{ID: "bt-headphones", Format: format})
	music, _ := engine.OpenStream(sona.StreamConfig{Name: "music", Format: format})
	_ = music.SetOutputs("bt-headphones")
	_ = music.SetRouteVolume("bt-headphones", 0.7)

	headphones.Close() // device unplugged
	fmt.Println("connected:", engine.Stats().Streams[0].Routes[0].Connected)

	_, _ = engine.AddOutput(sona.OutputConfig{ID: "bt-headphones", Format: format}) // plugged back in
	r := engine.Stats().Streams[0].Routes[0]
	fmt.Println("connected:", r.Connected, "volume:", r.Volume)
	// Output:
	// connected: false
	// connected: true volume: 0.7
}

func ExampleEngine_Subscribe() {
	engine, _ := sona.New(sona.Config{})
	events, stop := engine.Subscribe(8)

	format := sona.Format{SampleRate: 48000, Channels: 1}
	s, _ := engine.OpenStream(sona.StreamConfig{Name: "voice", Format: format})
	s.Close()
	stop()

	for ev := range events {
		fmt.Println(ev.Kind, ev.Stream)
	}
	engine.Close()
	// Output:
	// stream-opened 1
	// stream-closed 1
}

func ExampleStream_SetOutputs() {
	engine, _ := sona.New(sona.Config{})
	defer engine.Close()

	_, _ = engine.AddOutput(sona.OutputConfig{ID: "dac", Format: sona.Format{SampleRate: 48000, Channels: 2}})
	_, _ = engine.AddOutput(sona.OutputConfig{ID: "surround", Format: sona.Format{SampleRate: 48000, Channels: 6}})

	// Sample rates are converted per route.
	cd, _ := engine.OpenStream(sona.StreamConfig{Format: sona.Format{SampleRate: 44100, Channels: 2}})
	fmt.Println(cd.SetOutputs("dac"))

	// Stereo to 5.1 needs a layout-aware upmix, which isn't supported.
	err := cd.SetOutputs("surround")
	fmt.Println(errors.Is(err, sona.ErrFormatMismatch))
	// Output:
	// <nil>
	// true
}
