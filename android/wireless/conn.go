package wireless

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// ErrNotPaired means the phone's adb doesn't accept the key: it was never
// paired, or the user removed it under Wireless debugging's paired
// devices, or revoked debugging authorisations.
var ErrNotPaired = errors.New("wireless: the phone doesn't accept this key; pair again")

const (
	cmdCNXN = 0x4e584e43
	cmdOPEN = 0x4e45504f
	cmdOKAY = 0x59414b4f
	cmdCLSE = 0x45534c43
	cmdWRTE = 0x45545257
	cmdAUTH = 0x48545541
	cmdSTLS = 0x534c5453

	adbVersion  = 0x01000001
	stlsVersion = 0x01000000
	maxPayload  = 1024 * 1024
)

type message struct {
	cmd, arg0, arg1 uint32
	data            []byte
}

// A Conn is a connection to the phone's adb over Wireless debugging.
// It runs one command at a time.
type Conn struct {
	c      net.Conn
	nextID uint32
}

// Dial connects to the phone's adb at addr, the address Wireless
// debugging shows, with a paired key. On the phone itself, 127.0.0.1 and
// the port do, whichever network it is on.
func Dial(ctx context.Context, addr string, key *Key) (*Conn, error) {
	cert, err := key.certificate()
	if err != nil {
		return nil, err
	}
	var d net.Dialer
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("wireless: connecting to adb: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			raw.Close()
		}
	}()
	deadline, has := ctx.Deadline()
	if !has {
		deadline = time.Now().Add(30 * time.Second)
	}
	raw.SetDeadline(deadline)

	if err := writeMessage(raw, message{cmdCNXN, adbVersion, maxPayload, []byte("host::features=cmd\x00")}); err != nil {
		return nil, err
	}
	m, err := readMessage(raw)
	if err != nil {
		return nil, fmt.Errorf("wireless: adb's greeting: %w", err)
	}
	if m.cmd == cmdAUTH {
		return nil, errors.New("wireless: adb asked for the old authentication, not TLS: this isn't Wireless debugging")
	}
	if m.cmd != cmdSTLS {
		return nil, fmt.Errorf("wireless: adb answered %#x, not STLS", m.cmd)
	}
	if err := writeMessage(raw, message{cmdSTLS, stlsVersion, 0, nil}); err != nil {
		return nil, err
	}
	// The phone's certificate isn't checked: on the phone the connection
	// is over loopback, and the key is what the phone checks.
	conn := tls.Client(raw, &tls.Config{
		// adb's request lists authorities its keys are encoded in, which
		// no certificate matches, so Go would send none: offer it anyway.
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &cert, nil },
		InsecureSkipVerify:   true,
		MinVersion:           tls.VersionTLS13,
		MaxVersion:           tls.VersionTLS13,
	})
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrNotPaired, err)
	}
	m, err = readMessage(conn)
	if err != nil {
		// TLS 1.3 reports a refused client certificate only on the first
		// read.
		return nil, fmt.Errorf("%w (%v)", ErrNotPaired, err)
	}
	if m.cmd != cmdCNXN {
		return nil, fmt.Errorf("wireless: adb answered %#x, not CNXN", m.cmd)
	}
	conn.SetDeadline(time.Time{})
	ok = true
	return &Conn{c: conn, nextID: 1}, nil
}

// Shell runs command in the phone's shell, as adb shell does, and
// returns what it wrote. It returns when the command exits; a command
// that starts something in the background with setsid and nohup and
// closes its output returns at once.
func (c *Conn) Shell(ctx context.Context, command string) ([]byte, error) {
	if deadline, ok := ctx.Deadline(); ok {
		c.c.SetDeadline(deadline)
		defer c.c.SetDeadline(time.Time{})
	}
	local := c.nextID
	c.nextID++
	if err := writeMessage(c.c, message{cmdOPEN, local, 0, []byte("shell:" + command + "\x00")}); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	var remote uint32
	for {
		m, err := readMessage(c.c)
		if err != nil {
			return out.Bytes(), err
		}
		if m.arg1 != local {
			continue // another stream's
		}
		switch m.cmd {
		case cmdOKAY:
			remote = m.arg0
		case cmdWRTE:
			out.Write(m.data)
			if err := writeMessage(c.c, message{cmdOKAY, local, m.arg0, nil}); err != nil {
				return out.Bytes(), err
			}
		case cmdCLSE:
			if remote == 0 {
				return nil, fmt.Errorf("wireless: adb refused shell:%s", command)
			}
			writeMessage(c.c, message{cmdCLSE, local, remote, nil})
			return out.Bytes(), nil
		}
	}
}

// Close closes the connection.
func (c *Conn) Close() error { return c.c.Close() }

func writeMessage(w io.Writer, m message) error {
	b := make([]byte, 24, 24+len(m.data))
	binary.LittleEndian.PutUint32(b[0:], m.cmd)
	binary.LittleEndian.PutUint32(b[4:], m.arg0)
	binary.LittleEndian.PutUint32(b[8:], m.arg1)
	binary.LittleEndian.PutUint32(b[12:], uint32(len(m.data)))
	var sum uint32
	for _, c := range m.data {
		sum += uint32(c)
	}
	binary.LittleEndian.PutUint32(b[16:], sum)
	binary.LittleEndian.PutUint32(b[20:], m.cmd^0xffffffff)
	_, err := w.Write(append(b, m.data...))
	return err
}

func readMessage(r io.Reader) (message, error) {
	var h [24]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return message{}, err
	}
	m := message{
		cmd:  binary.LittleEndian.Uint32(h[0:]),
		arg0: binary.LittleEndian.Uint32(h[4:]),
		arg1: binary.LittleEndian.Uint32(h[8:]),
	}
	n := binary.LittleEndian.Uint32(h[12:])
	if binary.LittleEndian.Uint32(h[20:]) != m.cmd^0xffffffff || n > maxPayload {
		return message{}, errors.New("wireless: malformed adb message")
	}
	m.data = make([]byte, n)
	_, err := io.ReadFull(r, m.data)
	return m, err
}
