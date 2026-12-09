package wireless

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

var (
	// ErrWirelessDebuggingOff means Wireless debugging isn't on, or the
	// phone isn't on Wi-Fi, which it needs.
	ErrWirelessDebuggingOff = errors.New("wireless: Wireless debugging is off")
	// ErrNoPairingDialog means the phone isn't showing "Pair device with
	// pairing code", which is when it accepts pairing.
	ErrNoPairingDialog = errors.New("wireless: the pairing code dialog isn't open")
)

// FindLocal returns the address of service on this phone, found with
// Browse. Other phones on the network advertise the service too, so
// only addresses of this phone are used.
func FindLocal(ctx context.Context, service string) (string, error) {
	found, err := Browse(ctx, service)
	if err != nil {
		return "", err
	}
	var addrs []string
	for _, s := range found {
		for _, ip := range s.IPs {
			addrs = append(addrs, net.JoinHostPort(ip.String(), strconv.Itoa(s.Port)))
		}
		if len(s.IPs) == 0 {
			addrs = append(addrs, net.JoinHostPort("127.0.0.1", strconv.Itoa(s.Port)))
		}
	}
	return localAddr(service, addrs)
}

// localAddr returns the first of addrs, "host:port", that is this
// phone's and answers. Wireless debugging listens on the Wi-Fi address,
// and on some versions on loopback too, so both are tried.
func localAddr(service string, addrs []string) (string, error) {
	var tried []string
	for _, a := range addrs {
		host, port, err := net.SplitHostPort(a)
		if err != nil {
			continue
		}
		for _, h := range []string{"127.0.0.1", host} {
			if h != "127.0.0.1" && !isLocal(h) {
				continue
			}
			addr := net.JoinHostPort(h, port)
			tried = append(tried, addr)
			if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
				c.Close()
				return addr, nil
			}
		}
	}
	err := ErrWirelessDebuggingOff
	if service == PairingService {
		err = ErrNoPairingDialog
	}
	if len(addrs) == 0 {
		return "", fmt.Errorf("%w (not advertised)", err)
	}
	return "", fmt.Errorf("%w (%v advertised; tried %v)", err, addrs, tried)
}

// isLocal reports whether ip is an address of this device: a socket
// "connected" to it is bound to it. This needs no netlink, which Android
// denies apps.
func isLocal(ip string) bool {
	c, err := net.Dial("udp", net.JoinHostPort(ip, "9"))
	if err != nil {
		return false
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.Equal(net.ParseIP(ip))
}

// A Device is this phone's Wireless debugging, used by an app on it.
// Its key is kept in Dir.
type Device struct {
	// Dir is a directory private to the app, such as its files
	// directory, where the key is kept.
	Dir string
	// Name is how the phone lists the app under paired devices.
	Name string
	// Find, if set, returns the addresses, "host:port", service is
	// advertised at, such as from Android's NsdManager. Nil uses Browse.
	Find func(ctx context.Context, service string) ([]string, error)
}

func (d Device) find(ctx context.Context, service string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if d.Find == nil {
		return FindLocal(ctx, service)
	}
	addrs, err := d.Find(ctx, service)
	if err != nil {
		return "", err
	}
	return localAddr(service, addrs)
}

const (
	keyFile    = "adbkey.pem"
	pairedFile = "adbkey.paired"
)

func (d Device) key() (*Key, error) {
	path := filepath.Join(d.Dir, keyFile)
	if b, err := os.ReadFile(path); err == nil {
		return ParseKey(b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	k, err := NewKey(d.Name)
	if err != nil {
		return nil, err
	}
	b, err := k.Marshal()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return nil, err
	}
	return k, os.WriteFile(path, b, 0o600)
}

// Paired reports whether the app has paired. The user may have removed
// it since, which Run reports as ErrNotPaired.
func (d Device) Paired() bool {
	_, err := os.Stat(filepath.Join(d.Dir, pairedFile))
	return err == nil
}

// Pair pairs the app with this phone's Wireless debugging, with the code
// shown under "Pair device with pairing code", while it is shown.
func (d Device) Pair(ctx context.Context, code string) error {
	k, err := d.key()
	if err != nil {
		return err
	}
	addr, err := d.find(ctx, PairingService)
	if err != nil {
		return err
	}
	if err := Pair(ctx, addr, code, k); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(d.Dir, pairedFile), nil, 0o600)
}

// Run runs command as the shell user, through this phone's Wireless
// debugging, and returns its output.
func (d Device) Run(ctx context.Context, command string) ([]byte, error) {
	if !d.Paired() {
		return nil, ErrNotPaired
	}
	k, err := d.key()
	if err != nil {
		return nil, err
	}
	addr, err := d.find(ctx, ConnectService)
	if err != nil {
		return nil, err
	}
	c, err := Dial(ctx, addr, k)
	if err != nil {
		if errors.Is(err, ErrNotPaired) {
			os.Remove(filepath.Join(d.Dir, pairedFile))
		}
		return nil, err
	}
	defer c.Close()
	out, err := c.Shell(ctx, command)
	if err != nil {
		return out, fmt.Errorf("wireless: running the command: %w", err)
	}
	return out, nil
}
