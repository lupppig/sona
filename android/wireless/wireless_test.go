package wireless

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"filippo.io/edwards25519"
)

// genpoint is BoringSSL's script for M and N: hash the seed until the
// hash decodes as a point.
func genpoint(seed string) []byte {
	v := sha256.Sum256([]byte(seed))
	for {
		if _, err := new(edwards25519.Point).SetBytes(v[:]); err == nil {
			return v[:]
		}
		v = sha256.Sum256(v[:])
	}
}

func TestPointsAreBoringSSLs(t *testing.T) {
	if got := genpoint("edwards25519 point generation seed (M)"); !bytes.Equal(got, spakeM.Bytes()) {
		t.Errorf("M = %x, want %x", spakeM.Bytes(), got)
	}
	if got := genpoint("edwards25519 point generation seed (N)"); !bytes.Equal(got, spakeN.Bytes()) {
		t.Errorf("N = %x, want %x", spakeN.Bytes(), got)
	}
}

func spakePair(t *testing.T, pa, pb string) ([]byte, []byte) {
	t.Helper()
	a, err := newSpake2(alice, []byte("a\x00"), []byte("b\x00"), []byte(pa))
	if err != nil {
		t.Fatal(err)
	}
	b, err := newSpake2(bob, []byte("b\x00"), []byte("a\x00"), []byte(pb))
	if err != nil {
		t.Fatal(err)
	}
	ka, err := a.process(b.myMsg[:])
	if err != nil {
		t.Fatal(err)
	}
	kb, err := b.process(a.myMsg[:])
	if err != nil {
		t.Fatal(err)
	}
	return ka, kb
}

func TestSpake2AgreesOnlyWithTheSamePassword(t *testing.T) {
	for i := 0; i < 20; i++ { // password scalars of every residue mod 8
		pw := strings.Repeat("x", i)
		if ka, kb := spakePair(t, "123456"+pw, "123456"+pw); !bytes.Equal(ka, kb) {
			t.Fatalf("password %d: keys differ", i)
		}
	}
	if ka, kb := spakePair(t, "123456", "654321"); bytes.Equal(ka, kb) {
		t.Fatal("different passwords agreed")
	}
}

// fakePairingServer plays the phone's side of pairing with code.
func fakePairingServer(t *testing.T, code string) (addr string, got chan string) {
	t.Helper()
	k, err := NewKey("phone")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := k.certificate()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAnyClientCert,
		MinVersion:   tls.VersionTLS13,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		tc := c.(*tls.Conn)
		if err := tc.Handshake(); err != nil {
			return
		}
		state := tc.ConnectionState()
		exported, _ := state.ExportKeyingMaterial("adb-label\x00", nil, 64)
		s, _ := newSpake2(bob, []byte("adb pair server\x00"), []byte("adb pair client\x00"), append([]byte(code), exported...))
		theirs, err := readPacket(c, pairingSpake2)
		if err != nil {
			return
		}
		writePacket(c, pairingSpake2, s.myMsg[:])
		km, _ := s.process(theirs)
		aead, _ := pairingCipher(km)
		info, err := readPacket(c, pairingPeerInfo)
		if err != nil {
			return
		}
		nonce := make([]byte, aead.NonceSize())
		plain, err := aead.Open(nil, nonce, info, nil)
		if err != nil {
			return // a wrong code: the phone hangs up
		}
		got <- string(bytes.TrimRight(plain[1:], "\x00"))
		mine := make([]byte, peerInfoSize)
		mine[0] = 1
		writePacket(c, pairingPeerInfo, aead.Seal(nil, nonce, mine, nil))
	}()
	return ln.Addr().String(), got
}

func TestPair(t *testing.T) {
	key, err := NewKey("Sona")
	if err != nil {
		t.Fatal(err)
	}
	addr, got := fakePairingServer(t, "482913")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := Pair(ctx, addr, "482913", key); err != nil {
		t.Fatal(err)
	}
	if pub := <-got; pub != key.adbPublicKey() || !strings.HasSuffix(pub, " Sona") {
		t.Errorf("the phone got %q", pub)
	}

	addr, _ = fakePairingServer(t, "482913")
	if err := Pair(ctx, addr, "111111", key); !errors.Is(err, ErrWrongCode) {
		t.Errorf("wrong code: %v, want ErrWrongCode", err)
	}
}

func TestKeyRoundTrips(t *testing.T) {
	k, err := NewKey("Sona on Pixel")
	if err != nil {
		t.Fatal(err)
	}
	b, err := k.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	k2, err := ParseKey(b)
	if err != nil {
		t.Fatal(err)
	}
	if k2.adbPublicKey() != k.adbPublicKey() {
		t.Error("the parsed key differs")
	}
}

// fakeAdbd plays the phone's adb over TLS, accepting only allowed, and
// runs shell commands by echoing them.
func fakeAdbd(t *testing.T, allowed *Key) string {
	t.Helper()
	phone, _ := NewKey("phone")
	cert, _ := phone.certificate()
	// adbd names its keys' hashes as authorities, which match no
	// certificate's issuer.
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "ADB_KEY_HASH 0123abcd"}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &phone.rsa.PublicKey, phone.rsa)
	if err != nil {
		t.Fatal(err)
	}
	phoneCert, _ := x509.ParseCertificate(der)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer raw.Close()
				if m, err := readMessage(raw); err != nil || m.cmd != cmdCNXN {
					return
				}
				writeMessage(raw, message{cmdSTLS, stlsVersion, 0, nil})
				if m, err := readMessage(raw); err != nil || m.cmd != cmdSTLS {
					return
				}
				// adbd names authorities in its request, as the phone's
				// does; the client must send its certificate anyway.
				cas := x509.NewCertPool()
				cas.AddCert(phoneCert)
				c := tls.Server(raw, &tls.Config{
					Certificates: []tls.Certificate{cert},
					ClientAuth:   tls.RequireAnyClientCert,
					ClientCAs:    cas,
					MinVersion:   tls.VersionTLS13,
				})
				if err := c.Handshake(); err != nil {
					return
				}
				peer := c.ConnectionState().PeerCertificates[0]
				if !allowed.rsa.PublicKey.Equal(peer.PublicKey) {
					return // refused: closes the connection
				}
				writeMessage(c, message{cmdCNXN, adbVersion, maxPayload, []byte("device::features=cmd")})
				for {
					m, err := readMessage(c)
					if err != nil {
						return
					}
					if m.cmd != cmdOPEN {
						continue
					}
					cmd := strings.TrimSuffix(strings.TrimPrefix(string(m.data), "shell:"), "\x00")
					writeMessage(c, message{cmdOKAY, 77, m.arg0, nil})
					writeMessage(c, message{cmdWRTE, 77, m.arg0, []byte("ran " + cmd)})
					if a, err := readMessage(c); err != nil || a.cmd != cmdOKAY {
						return
					}
					writeMessage(c, message{cmdCLSE, 77, m.arg0, nil})
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func TestShell(t *testing.T) {
	key, _ := NewKey("Sona")
	addr := fakeAdbd(t, key)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, addr, key)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, cmd := range []string{"id", "getprop ro.build.version.sdk"} {
		out, err := c.Shell(ctx, cmd)
		if err != nil || string(out) != "ran "+cmd {
			t.Errorf("Shell(%q) = %q, %v", cmd, out, err)
		}
	}

	stranger, _ := NewKey("stranger")
	if _, err := Dial(ctx, addr, stranger); !errors.Is(err, ErrNotPaired) {
		t.Errorf("an unpaired key: %v, want ErrNotPaired", err)
	}
}

func TestLocalAddr(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	// Another phone's address isn't used, even if it advertises first.
	got, err := localAddr(ConnectService, []string{"192.0.2.7:1", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))})
	if err != nil || got != ln.Addr().String() {
		t.Errorf("got %q, %v", got, err)
	}
	if isLocal("192.0.2.7") {
		t.Error("a documentation address counts as local")
	}
	if !isLocal("127.0.0.1") {
		t.Error("loopback isn't local")
	}
	if _, err := localAddr(PairingService, nil); !errors.Is(err, ErrNoPairingDialog) {
		t.Errorf("nothing advertised: %v", err)
	}
}
