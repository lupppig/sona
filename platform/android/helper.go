package android

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lupppig/sona"
)

// ProtocolVersion is the version of the protocol between the Router and
// the helper. A helper refuses requests of another version.
const ProtocolVersion = 3

// ErrHelperNotRunning means the helper isn't running: the phone restarted
// since it was started, or it was never started. Start it with the
// command HelperCommand returns, or ADB.StartHelper.
var ErrHelperNotRunning = errors.New("android: Sona's helper isn't running")

// HelperMain is the helper's entry point, a class in the app's APK.
const HelperMain = "io.github.lupppig.sona.helper.HelperMain"

// HelperCommand returns the shell command that starts the helper of the
// app with the given package, to run in adb shell. It returns at once and
// leaves the helper running until the phone restarts, replacing a helper
// already running for the app.
func HelperCommand(pkg string) string {
	return "CLASSPATH=$(pm path " + pkg + " | head -n 1 | cut -d: -f2) " +
		"setsid nohup app_process /system/bin " + HelperMain + " " + pkg +
		" </dev/null >/dev/null 2>&1 &"
}

// property is the system property the helper publishes its port in.
func property(pkg string) string { return "debug.sona." + pkg }

const callTimeout = 5 * time.Second

// A transport connects to the helper.
type transport interface {
	dial() (net.Conn, error)
}

// onPhone reaches the helper from the app, on the same phone.
type onPhone struct{ pkg string }

func (t onPhone) dial() (net.Conn, error) {
	// By its path: Go in an app's process has no PATH.
	out, err := exec.Command("/system/bin/getprop", property(t.pkg)).Output()
	if err != nil {
		return nil, fmt.Errorf("android: reading the helper's port: %w", err)
	}
	return dialPort(strings.TrimSpace(string(out)))
}

func dialPort(port string) (net.Conn, error) {
	if port == "" {
		return nil, ErrHelperNotRunning
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), callTimeout)
	if err != nil {
		// The port is of a helper that has since exited.
		return nil, fmt.Errorf("%w (%v)", ErrHelperNotRunning, err)
	}
	return c, nil
}

// ADB reaches the helper of an app on a phone from a computer, through
// adb: the helper's port is forwarded to one on this computer. The helper
// serves adb as it serves the app.
type ADB struct {
	// Path is the adb executable. Empty means "adb" on the PATH.
	Path string
	// Serial selects the phone when several are connected (adb -s).
	Serial string

	mu     sync.Mutex
	remote string // the helper's port on the phone
	local  string // the port on this computer forwarded to it
}

func (a *ADB) command(args ...string) *exec.Cmd {
	path := a.Path
	if path == "" {
		path = "adb"
	}
	if a.Serial != "" {
		args = append([]string{"-s", a.Serial}, args...)
	}
	return exec.Command(path, args...)
}

func (a *ADB) run(args ...string) (string, error) {
	var stderr bytes.Buffer
	cmd := a.command(args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("android: adb %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(strings.ReplaceAll(string(out), "\r", "")), nil
}

// StartHelper starts the helper of the app with package pkg on the phone,
// replacing one already running.
func (a *ADB) StartHelper(pkg string) error {
	if _, err := a.run("shell", HelperCommand(pkg)); err != nil {
		return err
	}
	// It publishes its port once it serves.
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if c, err := a.transport(pkg).dial(); err == nil {
			c.Close()
			return nil
		}
	}
	return fmt.Errorf("android: the helper of %s didn't start; is the app installed?", pkg)
}

func (a *ADB) transport(pkg string) transport { return adbTransport{a, pkg} }

type adbTransport struct {
	a   *ADB
	pkg string
}

func (t adbTransport) dial() (net.Conn, error) {
	a := t.a
	remote, err := a.run("shell", "getprop", property(t.pkg))
	if err != nil {
		return nil, err
	}
	if remote == "" {
		return nil, ErrHelperNotRunning
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if remote != a.remote {
		// A new helper, on a new port: forward a port of this computer to it.
		local, err := a.run("forward", "tcp:0", "tcp:"+remote)
		if err != nil {
			return nil, err
		}
		if a.local != "" {
			a.run("forward", "--remove", "tcp:"+a.local)
		}
		a.remote, a.local = remote, local
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", a.local), callTimeout)
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrHelperNotRunning, err)
	}
	return c, nil
}

// send connects to the helper and sends req.
func send(t transport, req map[string]any) (net.Conn, *bufio.Reader, error) {
	c, err := t.dial()
	if err != nil {
		return nil, nil, err
	}
	req["protocol"] = ProtocolVersion
	line, err := json.Marshal(req)
	if err != nil {
		c.Close()
		return nil, nil, err
	}
	c.SetWriteDeadline(time.Now().Add(callTimeout))
	if _, err := fmt.Fprintf(c, "%s\n", line); err != nil {
		c.Close()
		return nil, nil, fmt.Errorf("%w (%v)", ErrHelperNotRunning, err)
	}
	return c, bufio.NewReader(c), nil
}

// call sends req to the helper and decodes its reply into reply.
func call(t transport, req map[string]any, reply any) error {
	c, r, err := send(t, req)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(callTimeout))
	line, err := r.ReadBytes('\n')
	if err != nil {
		// A helper refusing this caller closes the connection. Through
		// adb, a forward to a helper that has exited does the same.
		return fmt.Errorf("%w: it didn't answer %s (%v)", ErrHelperNotRunning, req["cmd"], err)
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

// watch calls connected each time it connects to the helper and changed
// for each change it reports, until stop is closed. It reconnects as the
// helper stops and starts, checking every retry.
func watch(t transport, retry time.Duration, stop <-chan struct{}, connected, changed func()) {
	for {
		c, r, err := send(t, map[string]any{"cmd": "watch"})
		if err == nil {
			connected()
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
			select {
			case <-stop:
				return
			default:
				changed() // the helper stopped
			}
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

// ownPackage returns the package of the app this process belongs to: an
// app's process is named after its package.
func ownPackage() (string, error) {
	b, err := os.ReadFile("/proc/self/cmdline")
	if err != nil {
		return "", fmt.Errorf("%w: android: Options.Package is required outside an app (%v)", sona.ErrInvalidConfig, err)
	}
	return packageOf(string(b))
}

// packageOf returns the app package an Android process's command line
// names.
func packageOf(cmdline string) (string, error) {
	name, _, _ := strings.Cut(cmdline, "\x00")
	name, _, _ = strings.Cut(name, ":") // a process of the app's other than its main one
	if name == "" || !strings.Contains(name, ".") || strings.Contains(name, "/") {
		return "", fmt.Errorf("%w: android: Options.Package is required outside an app", sona.ErrInvalidConfig)
	}
	return name, nil
}
