//go:build windows && (amd64 || arm64)

// Command winroute routes running applications' audio between Windows
// output devices from the command line. It exercises the two mechanisms in
// platform/wasapi:
//
//	winroute list
//	    Output devices, and applications with audio sessions.
//	winroute move <app> <device|default>
//	    Make the application play on device (Windows' per-application
//	    default device). The application's own audio moves; nothing is
//	    captured. Windows remembers this for the executable until it is
//	    set back with "default".
//	winroute capture [-volume v] <app> <device>...
//	    Capture the application's audio and play it on the given devices
//	    as well, until interrupted. The application keeps playing on its
//	    own device.
//
// <app> is a process ID or an executable name such as Spotify.exe.
// <device> is an endpoint ID or part of a device name.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lupppig/sona"
	"github.com/lupppig/sona/platform/wasapi"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "list":
		err = list()
	case "move":
		err = move(os.Args[2:])
	case "capture":
		err = capture(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "winroute:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  winroute list
  winroute move <app> <device|default>
  winroute capture [-volume v] <app> <device>...`)
	os.Exit(2)
}

func list() error {
	devices, err := wasapi.OutputDevices()
	if err != nil {
		return err
	}
	names := map[sona.DeviceID]string{}
	fmt.Println("Output devices:")
	for _, d := range devices {
		mark := " "
		if d.Default {
			mark = "*"
		}
		fmt.Printf(" %s %-45s %v\n   %s\n", mark, d.Name, d.Format, d.ID)
		names[d.ID] = d.Name
	}
	sessions, err := wasapi.Sessions()
	if err != nil {
		return err
	}
	fmt.Println("\nApplications:")
	for _, s := range sessions {
		state := "idle"
		if s.Active {
			state = "playing"
		}
		app := filepath.Base(s.Executable)
		if s.Executable == "" {
			app = "?"
		}
		chosen := ""
		if id, err := wasapi.AppOutput(s.ProcessID); err == nil && id != "" {
			chosen = " (moved to " + names[id] + ")"
		}
		fmt.Printf("  %6d %-24s %-8s on %s%s\n", s.ProcessID, app, state, names[s.Device], chosen)
	}
	return nil
}

func move(args []string) error {
	if len(args) != 2 {
		usage()
	}
	pid, err := findApp(args[0])
	if err != nil {
		return err
	}
	var id sona.DeviceID
	if args[1] != "default" {
		d, err := findDevice(args[1])
		if err != nil {
			return err
		}
		id = d.ID
	}
	if err := wasapi.SetAppOutput(pid, id); err != nil {
		return err
	}
	fmt.Println("done. Applications that ignore default-device changes move when they next open a stream.")
	return nil
}

func capture(args []string) error {
	fs := flag.NewFlagSet("capture", flag.ExitOnError)
	volume := fs.Float64("volume", 1, "linear volume of the captured audio, 0 to 4")
	fs.Parse(args)
	if fs.NArg() < 2 {
		usage()
	}
	pid, err := findApp(fs.Arg(0))
	if err != nil {
		return err
	}
	var targets []sona.DeviceID
	for _, name := range fs.Args()[1:] {
		d, err := findDevice(name)
		if err != nil {
			return err
		}
		targets = append(targets, d.ID)
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	engine, err := sona.New(sona.Config{Logger: log})
	if err != nil {
		return err
	}
	defer engine.Close()
	backend, err := wasapi.Start(engine, wasapi.Options{Logger: log})
	if err != nil {
		return err
	}
	defer backend.Close()
	c, err := wasapi.CaptureProcess(engine, pid, wasapi.CaptureOptions{Logger: log})
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Stream().SetVolume(float32(*volume)); err != nil {
		return err
	}
	if err := c.Stream().SetOutputs(targets...); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "capturing; press Ctrl-C to stop")

	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	select {
	case <-interrupt:
	case <-c.Done():
		if !errors.Is(c.Err(), wasapi.ErrProcessExited) {
			return c.Err()
		}
		fmt.Fprintln(os.Stderr, "the application exited")
	}
	for _, r := range engine.Stats().Streams {
		for _, rt := range r.Routes {
			fmt.Fprintf(os.Stderr, "route to %s: underrun %d frames, overrun %d frames\n", rt.Device, rt.UnderrunFrames, rt.OverrunFrames)
		}
	}
	return nil
}

// findApp resolves a process ID or executable name among the processes
// with audio sessions.
func findApp(arg string) (uint32, error) {
	if pid, err := strconv.ParseUint(arg, 10, 32); err == nil {
		return uint32(pid), nil
	}
	sessions, err := wasapi.Sessions()
	if err != nil {
		return 0, err
	}
	var found []uint32
	for _, s := range sessions {
		if strings.EqualFold(filepath.Base(s.Executable), arg) || strings.EqualFold(strings.TrimSuffix(filepath.Base(s.Executable), ".exe"), arg) {
			found = appendUnique(found, s.ProcessID)
		}
	}
	switch len(found) {
	case 0:
		return 0, fmt.Errorf("no application %q has an audio session; see winroute list", arg)
	case 1:
		return found[0], nil
	default:
		return 0, fmt.Errorf("%q matches processes %v; give a process ID", arg, found)
	}
}

func findDevice(arg string) (wasapi.Device, error) {
	devices, err := wasapi.OutputDevices()
	if err != nil {
		return wasapi.Device{}, err
	}
	var found []wasapi.Device
	for _, d := range devices {
		if string(d.ID) == arg {
			return d, nil
		}
		if strings.Contains(strings.ToLower(d.Name), strings.ToLower(arg)) {
			found = append(found, d)
		}
	}
	switch len(found) {
	case 0:
		return wasapi.Device{}, fmt.Errorf("no output device matches %q; see winroute list", arg)
	case 1:
		return found[0], nil
	default:
		return wasapi.Device{}, fmt.Errorf("%q matches %d devices; be more specific or give the ID", arg, len(found))
	}
}

func appendUnique(s []uint32, v uint32) []uint32 {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}
