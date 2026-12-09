package android

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// ProtocolVersion is the version of the protocol between the Router and
// the helper. A helper refuses requests of another version.
const ProtocolVersion = 2

// ErrHelperNotRunning means the helper isn't running: the phone restarted
// since it was started, or it was never started. Start it with the
// command HelperCommand returns.
var ErrHelperNotRunning = errors.New("android: Sona's helper isn't running")

// HelperMain is the helper's entry point, a class in the app's APK.
const HelperMain = "io.github.lupppig.sona.helper.HelperMain"

// HelperCommand returns the shell command that starts the helper of the
// app with the given package, to run in adb shell. It returns at once and
// leaves the helper running until the phone restarts.
func HelperCommand(pkg string) string {
	return "CLASSPATH=$(pm path " + pkg + " | head -n 1 | cut -d: -f2) " +
		"setsid nohup app_process /system/bin " + HelperMain + " " + pkg +
		" </dev/null >/dev/null 2>&1 &"
}

const (
	callTimeout = 5 * time.Second
	addressFile = "helper.json"
)

// address is where the helper listens, as it announced itself.
type address struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

func readAddress(dir string) (address, error) {
	var a address
	b, err := os.ReadFile(filepath.Join(dir, addressFile))
	if errors.Is(err, os.ErrNotExist) {
		return a, ErrHelperNotRunning
	}
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(b, &a); err != nil {
		return a, fmt.Errorf("android: reading the helper's address: %w", err)
	}
	if a.Port <= 0 || a.Token == "" {
		return a, ErrHelperNotRunning
	}
	return a, nil
}

func writeAddress(dir string, a address) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, addressFile), b)
}

// dial connects to the helper and sends the token and req.
func dial(dir string, req map[string]any) (net.Conn, *bufio.Reader, error) {
	a, err := readAddress(dir)
	if err != nil {
		return nil, nil, err
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(a.Port)), callTimeout)
	if err != nil {
		// The address is from a helper that has since exited, for
		// example before the phone restarted.
		return nil, nil, fmt.Errorf("%w (%v)", ErrHelperNotRunning, err)
	}
	req["protocol"] = ProtocolVersion
	line, err := json.Marshal(req)
	if err != nil {
		c.Close()
		return nil, nil, err
	}
	c.SetWriteDeadline(time.Now().Add(callTimeout))
	if _, err := fmt.Fprintf(c, "%s\n%s\n", a.Token, line); err != nil {
		c.Close()
		return nil, nil, fmt.Errorf("%w (%v)", ErrHelperNotRunning, err)
	}
	return c, bufio.NewReader(c), nil
}

// call sends req to the helper and decodes its reply into reply.
func call(dir string, req map[string]any, reply any) error {
	c, r, err := dial(dir, req)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(callTimeout))
	line, err := r.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("android: the helper didn't answer %s: %w", req["cmd"], err)
	}
	var failed struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(line, &failed); err != nil {
		return fmt.Errorf("android: the helper's reply to %s: %w", req["cmd"], err)
	}
	if failed.Error != "" {
		return fmt.Errorf("android: the helper refused %s: %s", req["cmd"], failed.Error)
	}
	if reply == nil {
		return nil
	}
	return json.Unmarshal(line, reply)
}

// watch calls changed for each change the helper reports, and once when
// it connects, until stop is closed. It reconnects as the helper stops
// and starts, checking every retry.
func watch(dir string, retry time.Duration, stop <-chan struct{}, changed func()) {
	for {
		c, r, err := dial(dir, map[string]any{"cmd": "watch"})
		if err == nil {
			changed() // the helper may have just started
			done := make(chan struct{})
			go func() {
				select {
				case <-stop:
					c.Close()
				case <-done:
				}
			}()
			for {
				if _, err := r.ReadBytes('\n'); err != nil {
					break
				}
				changed()
			}
			close(done)
			c.Close()
			changed() // the helper stopped
		}
		select {
		case <-stop:
			return
		case <-time.After(retry):
		}
	}
}

func writeFileAtomic(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
