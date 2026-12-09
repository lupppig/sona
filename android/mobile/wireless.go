package mobile

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/lupppig/sona/android/wireless"
	"github.com/lupppig/sona/platform/android"
)

// Starting the helper from the phone, through Wireless debugging: see
// package wireless. The key is kept in the router's directory.

// PortFinder finds where a service is advertised, with Android's
// NsdManager, which sees answers Go's own mDNS query may not.
type PortFinder interface {
	// Find returns the addresses of service, such as
	// "_adb-tls-pairing._tcp", as "host:port" separated by commas; ""
	// for none. It may block for a few seconds.
	Find(service string) string
}

var finder PortFinder

// SetPortFinder sets how services are found; the library sets it.
func SetPortFinder(f PortFinder) { finder = f }

func device(dir string) wireless.Device {
	return wireless.Device{Dir: dir, Name: "Sona", Find: func(ctx context.Context, service string) ([]string, error) {
		var addrs []string
		if f := finder; f != nil {
			for _, a := range strings.Split(f.Find(strings.TrimSuffix(service, ".local.")), ",") {
				if a = strings.TrimSpace(a); a != "" {
					addrs = append(addrs, a)
				}
			}
		}
		if len(addrs) == 0 {
			found, err := wireless.Browse(ctx, service)
			if err != nil {
				return nil, err
			}
			for _, s := range found {
				for _, ip := range s.IPs {
					addrs = append(addrs, net.JoinHostPort(ip.String(), strconv.Itoa(s.Port)))
				}
			}
		}
		return addrs, nil
	}}
}

// WirelessPaired reports whether the app has paired with the phone's
// Wireless debugging.
func WirelessPaired(dir string) bool { return device(dir).Paired() }

// PairWireless pairs with the phone's Wireless debugging, with the code
// "Pair device with pairing code" shows while it shows it.
func PairWireless(dir, code string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return errors.New("the pairing code has six digits")
	}
	return describe(device(dir).Pair(ctx, code))
}

// StartHelperWireless starts the helper of the app with package pkg as
// the shell user through the phone's Wireless debugging, and grants the
// app WRITE_SECURE_SETTINGS, so that it can turn Wireless debugging on
// itself after a reboot, if its manifest asks for it. It returns once
// the helper answers.
func StartHelperWireless(dir, pkg string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := "pm grant " + pkg + " android.permission.WRITE_SECURE_SETTINGS >/dev/null 2>&1; " + android.HelperCommand(pkg)
	if _, err := device(dir).Run(ctx, cmd); err != nil {
		return describe(err)
	}
	r, err := android.NewRouter(android.Options{Dir: dir, Package: pkg})
	if err != nil {
		return err
	}
	defer r.Close()
	for ctx.Err() == nil {
		if r.HelperRunning() {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("the helper didn't start")
}

// WirelessError values say which step a failure needs, for the app to
// show; they start errors from PairWireless and StartHelperWireless.
const (
	ErrWirelessOff = "wireless-off"
	ErrNoDialog    = "no-pairing-dialog"
	ErrWrongCode   = "wrong-code"
	ErrNotPaired   = "not-paired"
)

// describe prefixes the errors an app guides the user through with a
// code it can match, as gomobile passes errors as messages.
func describe(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, wireless.ErrWirelessDebuggingOff):
		return fmt.Errorf("%s: turn on Wireless debugging, on Wi-Fi: %w", ErrWirelessOff, err)
	case errors.Is(err, wireless.ErrNoPairingDialog):
		return fmt.Errorf("%s: open Wireless debugging, then Pair device with pairing code: %w", ErrNoDialog, err)
	case errors.Is(err, wireless.ErrWrongCode):
		return fmt.Errorf("%s: %w", ErrWrongCode, err)
	case errors.Is(err, wireless.ErrNotPaired):
		return fmt.Errorf("%s: %w", ErrNotPaired, err)
	}
	return err
}
