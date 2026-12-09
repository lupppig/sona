package wireless

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// ErrWrongCode means the phone refused the pairing code, or the code
// expired: Android shows a new one each time the pairing dialog opens.
var ErrWrongCode = errors.New("wireless: wrong or expired pairing code")

const (
	pairingVersion  = 1
	pairingSpake2   = 0
	pairingPeerInfo = 1
	peerInfoSize    = 8192
	peerRSAKey      = 0
)

// Pair pairs key with the phone's Wireless debugging, as adb pair does:
// addr is the address of its pairing service, shown with the code under
// "Pair device with pairing code", and code is that code.
func Pair(ctx context.Context, addr, code string, key *Key) error {
	cert, err := key.certificate()
	if err != nil {
		return err
	}
	var d net.Dialer
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("wireless: connecting to the pairing service: %w", err)
	}
	defer raw.Close()
	if deadline, ok := ctx.Deadline(); ok {
		raw.SetDeadline(deadline)
	} else {
		raw.SetDeadline(time.Now().Add(30 * time.Second))
	}
	// The phone checks no certificate in pairing: the code authenticates.
	conn := tls.Client(raw, &tls.Config{
		// adb's request lists authorities its keys are encoded in, which
		// no certificate matches, so Go would send none: offer it anyway.
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &cert, nil },
		InsecureSkipVerify:   true,
		MinVersion:           tls.VersionTLS13,
		MaxVersion:           tls.VersionTLS13,
	})
	if err := conn.HandshakeContext(ctx); err != nil {
		return fmt.Errorf("wireless: pairing handshake: %w", err)
	}
	// The password is the code and keying material of this TLS session,
	// so the exchange can't be relayed to another.
	state := conn.ConnectionState()
	exported, err := state.ExportKeyingMaterial("adb-label\x00", nil, 64)
	if err != nil {
		return err
	}
	s, err := newSpake2(alice, []byte("adb pair client\x00"), []byte("adb pair server\x00"), append([]byte(code), exported...))
	if err != nil {
		return err
	}
	if err := writePacket(conn, pairingSpake2, s.myMsg[:]); err != nil {
		return err
	}
	theirMsg, err := readPacket(conn, pairingSpake2)
	if err != nil {
		return err
	}
	keyMaterial, err := s.process(theirMsg)
	if err != nil {
		return err
	}
	aead, err := pairingCipher(keyMaterial)
	if err != nil {
		return err
	}

	info := make([]byte, peerInfoSize)
	info[0] = peerRSAKey
	pub := key.adbPublicKey()
	if len(pub)+1 > peerInfoSize-1 {
		return errors.New("wireless: key name too long")
	}
	copy(info[1:], pub)
	// Each side's first message uses nonce 0.
	nonce := make([]byte, aead.NonceSize())
	if err := writePacket(conn, pairingPeerInfo, aead.Seal(nil, nonce, info, nil)); err != nil {
		return err
	}
	theirInfo, err := readPacket(conn, pairingPeerInfo)
	if err != nil {
		// The phone closes the connection when the code is wrong.
		return fmt.Errorf("%w (%v)", ErrWrongCode, err)
	}
	if _, err := aead.Open(nil, nonce, theirInfo, nil); err != nil {
		return ErrWrongCode
	}
	return nil
}

func pairingCipher(keyMaterial []byte) (cipher.AEAD, error) {
	k, err := hkdf.Key(sha256.New, keyMaterial, nil, "adb pairing_auth aes-128-gcm key", 16)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func writePacket(w io.Writer, typ byte, payload []byte) error {
	h := make([]byte, 6, 6+len(payload))
	h[0], h[1] = pairingVersion, typ
	binary.BigEndian.PutUint32(h[2:], uint32(len(payload)))
	_, err := w.Write(append(h, payload...))
	return err
}

func readPacket(r io.Reader, typ byte) ([]byte, error) {
	var h [6]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(h[2:])
	if h[0] != pairingVersion || h[1] != typ || n == 0 || n > 2*peerInfoSize {
		return nil, fmt.Errorf("wireless: unexpected pairing packet (version %d, type %d, %d bytes)", h[0], h[1], n)
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}
