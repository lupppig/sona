package browser

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFrameRoundTrip(t *testing.T) {
	var b bytes.Buffer
	for _, msg := range []string{`{"type":"state"}`, `{}`} {
		if err := WriteFrame(&b, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{`{"type":"state"}`, `{}`} {
		got, err := ReadFrame(&b)
		if err != nil || string(got) != want {
			t.Fatalf("ReadFrame = %q, %v; want %q", got, err, want)
		}
	}
	if _, err := ReadFrame(&b); !errors.Is(err, io.EOF) {
		t.Errorf("at end: %v, want EOF", err)
	}
	if _, err := ReadFrame(bytes.NewReader([]byte{5, 0, 0, 0, '{'})); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("truncated frame: %v, want ErrUnexpectedEOF", err)
	}
	if _, err := ReadFrame(bytes.NewReader([]byte{0, 0, 0, 0x10})); err == nil {
		t.Error("oversized frame accepted")
	}
}

func TestCommandJSON(t *testing.T) {
	for _, c := range []struct {
		cmd  Command
		want string
	}{
		{Command{Type: RouteTab, TabID: 3, Devices: []string{"Speakers"}}, `{"devices":["Speakers"],"tabId":3,"type":"route"}`},
		{Command{Type: RouteTab, TabID: 3}, `{"devices":[],"tabId":3,"type":"route"}`},
		{Command{Type: SetVolume, TabID: 1, Volume: 0}, `{"tabId":1,"type":"volume","volume":0}`},
		{Command{Type: SetMuted, TabID: 1, Muted: true}, `{"muted":true,"tabId":1,"type":"mute"}`},
	} {
		got, err := json.Marshal(c.cmd)
		if err != nil || string(got) != c.want {
			t.Errorf("%+v: %s, %v; want %s", c.cmd, got, err, c.want)
		}
	}
	for _, bad := range []Command{{Type: SetVolume, Volume: 1.5}, {Type: "capture"}} {
		if _, err := json.Marshal(bad); err == nil {
			t.Errorf("%+v marshalled", bad)
		}
	}
}

// fakeBrowser is the browser's end of a host's stdin and stdout.
type fakeBrowser struct {
	t        *testing.T
	toHost   *io.PipeWriter
	fromHost *io.PipeReader
	frames   chan string
}

func newFakeBrowser(t *testing.T) (*fakeBrowser, io.Reader, io.Writer) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	b := &fakeBrowser{t: t, toHost: inW, fromHost: outR, frames: make(chan string, 16)}
	go func() {
		for {
			f, err := ReadFrame(outR)
			if err != nil {
				close(b.frames)
				return
			}
			b.frames <- string(f)
		}
	}()
	return b, inR, outW
}

func (b *fakeBrowser) send(msg string) {
	b.t.Helper()
	if err := WriteFrame(b.toHost, []byte(msg)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *fakeBrowser) expect(want string) {
	b.t.Helper()
	select {
	case got := <-b.frames:
		if got != want {
			b.t.Fatalf("browser received %s, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		b.t.Fatalf("browser did not receive %s", want)
	}
}

func socketPath(t *testing.T) string {
	// Unix socket paths are limited to about 100 bytes, which t.TempDir
	// can exceed.
	dir, err := os.MkdirTemp("", "sona")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "b.sock")
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

const testState = `{"type":"state","version":1,"browser":"Brave","tabs":[{"tabId":7,"title":"Song","site":"youtube.com","volume":1,"muted":false,"devices":["Speakers"],"error":""}],"devices":["Speakers","Headset"],"otherAudible":2}`

func TestHostAndServer(t *testing.T) {
	path := socketPath(t)
	var changes atomic.Int32
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := Listen(path, func() { changes.Add(1) }, log)
	if err != nil {
		t.Fatal(err)
	}

	browser, in, out := newFakeBrowser(t)
	hostDone := make(chan error, 1)
	go func() {
		hostDone <- RunHost(in, out, HostConfig{
			Dial:       func() (net.Conn, error) { return net.Dial("unix", path) },
			Executable: `C:\Program Files\Brave\brave.exe`,
		})
	}()

	// The app greets the host, which passes it on so the extension reports.
	browser.expect(`{"type":"hello"}`)
	browser.send(testState)
	waitFor(t, "the state", func() bool { return len(srv.Browsers()) == 1 })
	b := srv.Browsers()[0]
	if b.Executable != `C:\Program Files\Brave\brave.exe` || b.State.Browser != "Brave" ||
		len(b.State.Tabs) != 1 || b.State.Tabs[0].Devices[0] != "Speakers" || b.State.OtherAudible != 2 {
		t.Fatalf("server has %+v", b)
	}

	// Levels are kept for the meters, without calling onChange.
	if got := srv.TabLevels(b.ID); got != nil {
		t.Errorf("TabLevels before any report = %v, want nil", got)
	}
	before := changes.Load()
	browser.send(`{"type":"levels","version":1,"levels":{"7":0.5,"8":3}}`)
	waitFor(t, "the levels", func() bool { return srv.TabLevels(b.ID)[7] == 0.5 })
	if got := srv.TabLevels(b.ID)[8]; got != 1 {
		t.Errorf("level above full scale reads %v, want 1", got)
	}
	browser.send(`{"type":"levels","version":1,"levels":{"7":0}}`)
	waitFor(t, "silence", func() bool { _, ok := srv.TabLevels(b.ID)[7]; return !ok })
	if changes.Load() != before {
		t.Error("levels called onChange")
	}

	if err := srv.Send(b.ID, Command{Type: RouteTab, TabID: 7, Devices: []string{"Headset"}}); err != nil {
		t.Fatal(err)
	}
	browser.expect(`{"devices":["Headset"],"tabId":7,"type":"route"}`)
	if err := srv.Send(b.ID+1, Command{Type: SetMuted, TabID: 7}); err == nil {
		t.Error("Send to an unknown browser succeeded")
	}

	// The app restarts. The host reconnects and replays the last state,
	// so the new app knows the tabs before the extension reports again.
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	srv, err = Listen(path, func() {}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	browser.expect(`{"type":"hello"}`)
	waitFor(t, "the replayed state", func() bool { return len(srv.Browsers()) == 1 })
	if got := srv.Browsers()[0].State.Tabs[0].Title; got != "Song" {
		t.Errorf("replayed tab title %q", got)
	}

	// The browser closes the connection: the host exits, and the app
	// forgets the browser.
	browser.toHost.Close()
	select {
	case err := <-hostDone:
		if err != nil {
			t.Errorf("RunHost: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host did not exit when the browser disconnected")
	}
	waitFor(t, "the browser to be forgotten", func() bool { return len(srv.Browsers()) == 0 })
	if changes.Load() == 0 {
		t.Error("onChange was never called")
	}
}

func TestHostWaitsForApp(t *testing.T) {
	path := socketPath(t)
	browser, in, out := newFakeBrowser(t)
	go RunHost(in, out, HostConfig{Dial: func() (net.Conn, error) { return net.Dial("unix", path) }})
	defer browser.toHost.Close()

	// No app yet: the host keeps the state for when one starts.
	browser.send(testState)
	time.Sleep(100 * time.Millisecond)
	srv, err := Listen(path, func() {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	waitFor(t, "the host to connect", func() bool { return len(srv.Browsers()) == 1 })
	browser.expect(`{"type":"hello"}`)
}

func TestServerIgnoresBadMessages(t *testing.T) {
	path := socketPath(t)
	srv, err := Listen(path, func() {}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, "not json\n"+strings.Replace(testState, `"version":1`, `"version":99`, 1)+"\n"+`{"type":"other"}`+"\n")
	time.Sleep(100 * time.Millisecond)
	if bs := srv.Browsers(); len(bs) != 0 {
		t.Errorf("server accepted %+v", bs)
	}
}
