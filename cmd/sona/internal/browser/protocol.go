// Package browser connects the Sona app to its browser extension, which
// routes individual tabs (browser/chromium in the repository).
//
// A browser can only talk to a local program it starts itself, through
// native messaging: length-prefixed JSON over the program's stdin and
// stdout. So the browser starts Sona's executable in host mode (RunHost),
// which relays between the browser and the running app over a per-user
// Unix socket (Server). The host keeps running, and reconnecting, if the
// app isn't running yet.
//
// Messages are JSON objects with a "type". The extension sends "state"
// whenever its routed tabs change; the app sends commands for those tabs.
// The host adds a "host" message identifying the browser executable.
package browser

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	// HostName is the native messaging host's registered name.
	HostName = "com.sona.browser"
	// ExtensionID is the extension's ID, fixed by the public key in its
	// manifest. Only this extension may start the host.
	ExtensionID = "jkolgniindjemcbfcbnmobmodkdjcfam"
	// ProtocolVersion is the version of the messages, checked so that an
	// old extension and a new app fail clearly rather than misbehave.
	ProtocolVersion = 1
)

// AllowedOrigin is the extension's origin, as host manifests list it and
// as the browser passes it to the host as its first argument.
const AllowedOrigin = "chrome-extension://" + ExtensionID + "/"

// maxFrame bounds a message from the browser. Chrome allows up to 64 MiB;
// the extension's state messages are a few kilobytes.
const maxFrame = 1 << 20

// State is what the extension reports: the tabs it routes.
type State struct {
	Type    string `json:"type"` // "state"
	Version int    `json:"version"`
	Browser string `json:"browser"`
	Tabs    []Tab  `json:"tabs"`
	// Devices names the output devices the browser can play to.
	Devices []string `json:"devices"`
	// OtherAudible counts tabs playing audio that aren't routed. The
	// extension can't see their titles without the "tabs" permission.
	OtherAudible int `json:"otherAudible"`
}

// Tab is one routed tab.
type Tab struct {
	ID     int     `json:"tabId"`
	Title  string  `json:"title"`
	Site   string  `json:"site"`
	Volume float64 `json:"volume"`
	Muted  bool    `json:"muted"`
	// Devices names the output devices the tab plays on. Names are what
	// Windows calls the devices, which is how browser and app match them.
	Devices []string `json:"devices"`
	Error   string   `json:"error"`
}

// Command is a command from the app for a routed tab. The extension
// refuses commands for tabs the user hasn't routed in the browser.
type Command struct {
	Type    CommandType
	TabID   int
	Devices []string // for RouteTab; empty returns the tab to the browser
	Volume  float64  // for SetVolume, in [0, 1]
	Muted   bool     // for SetMuted
}

// CommandType selects what a Command does.
type CommandType string

const (
	RouteTab  CommandType = "route"
	SetVolume CommandType = "volume"
	SetMuted  CommandType = "mute"
)

// MarshalJSON writes only the fields of the command's type, in the form
// the extension validates.
func (c Command) MarshalJSON() ([]byte, error) {
	m := map[string]any{"type": c.Type, "tabId": c.TabID}
	switch c.Type {
	case RouteTab:
		devices := c.Devices
		if devices == nil {
			devices = []string{}
		}
		m["devices"] = devices
	case SetVolume:
		if !(c.Volume >= 0 && c.Volume <= 1) {
			return nil, fmt.Errorf("browser: volume %v out of range [0, 1]", c.Volume)
		}
		m["volume"] = c.Volume
	case SetMuted:
		m["muted"] = c.Muted
	default:
		return nil, fmt.Errorf("browser: unknown command %q", c.Type)
	}
	return json.Marshal(m)
}

// ReadFrame reads one native messaging message: a 32-bit length in native
// (little-endian) byte order, then that many bytes of JSON.
func ReadFrame(r io.Reader) ([]byte, error) {
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return nil, err // io.EOF when the browser closes the connection
	}
	if n > maxFrame {
		return nil, fmt.Errorf("browser: message of %d bytes exceeds %d", n, maxFrame)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return b, nil
}

// WriteFrame writes one native messaging message. The browser accepts at
// most 1 MB from a host.
func WriteFrame(w io.Writer, msg []byte) error {
	if len(msg) > maxFrame {
		return fmt.Errorf("browser: message of %d bytes exceeds %d", len(msg), maxFrame)
	}
	b := make([]byte, 4+len(msg))
	binary.LittleEndian.PutUint32(b, uint32(len(msg)))
	copy(b[4:], msg)
	_, err := w.Write(b)
	return err
}
