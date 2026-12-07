package browser

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// redialDelay is how often the host retries connecting to the app.
const redialDelay = 2 * time.Second

// HostConfig configures RunHost.
type HostConfig struct {
	// Dial connects to the app's Server.
	Dial func() (net.Conn, error)
	// Executable is the browser's executable path, which the app uses to
	// show tabs under the browser's own card.
	Executable string
}

// RunHost relays between a browser, which started this process and talks
// native messaging on in and out, and the app. It connects to the app,
// retrying while the app isn't running, and returns when the browser
// closes the connection (nil) or a message can't be read or written.
func RunHost(in io.Reader, out io.Writer, cfg HostConfig) error {
	frames := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		for {
			b, err := ReadFrame(in)
			if err != nil {
				readErr <- err
				return
			}
			frames <- b
		}
	}()

	toBrowser := &frameWriter{w: out}
	hostLine, _ := json.Marshal(map[string]string{"type": "host", "executable": cfg.Executable})
	hostLine = append(hostLine, '\n')

	var (
		conn     net.Conn
		connDone chan error // closed by the reader of the current connection
		latest   []byte     // the last state message, replayed on reconnect
	)
	redial := time.NewTimer(0)
	defer redial.Stop()
	disconnect := func() {
		if conn != nil {
			conn.Close()
			<-connDone
			conn, connDone = nil, nil
		}
	}
	defer disconnect()

	for {
		select {
		case err := <-readErr:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err

		case b := <-frames:
			line, isState, err := toLine(b)
			if err != nil {
				continue // not JSON; the extension never sends this
			}
			if isState {
				latest = line
			}
			if conn != nil {
				if _, err := conn.Write(line); err != nil {
					disconnect()
					redial.Reset(redialDelay)
				}
			}

		case err := <-connDone:
			conn.Close()
			conn, connDone = nil, nil
			if err != nil {
				return err // writing to the browser failed
			}
			redial.Reset(redialDelay)

		case <-redial.C:
			c, err := cfg.Dial()
			if err != nil {
				redial.Reset(redialDelay)
				continue
			}
			greeting := append(append([]byte{}, hostLine...), latest...)
			if _, err := c.Write(greeting); err != nil {
				c.Close()
				redial.Reset(redialDelay)
				continue
			}
			conn, connDone = c, make(chan error, 1)
			go relayToBrowser(c, toBrowser, connDone)
		}
	}
}

// relayToBrowser forwards the app's messages, one JSON object per line, to
// the browser until the connection ends. It reports an error only if
// writing to the browser failed.
func relayToBrowser(c net.Conn, w *frameWriter, done chan<- error) {
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 64*1024), maxFrame)
	for sc.Scan() {
		if err := w.write(sc.Bytes()); err != nil {
			done <- err
			return
		}
	}
	done <- nil
}

// toLine turns a message from the browser into one line for the app, and
// reports whether it is a state message.
func toLine(msg []byte) (line []byte, isState bool, err error) {
	var b bytes.Buffer
	if err := json.Compact(&b, msg); err != nil {
		return nil, false, err
	}
	var head struct{ Type string }
	if err := json.Unmarshal(msg, &head); err != nil {
		return nil, false, err
	}
	b.WriteByte('\n')
	return b.Bytes(), head.Type == "state", nil
}

type frameWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (f *frameWriter) write(msg []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return WriteFrame(f.w, msg)
}
