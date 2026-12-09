package wireless

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"math/big"
	"time"
)

// A Key identifies this app to the phone's adb, as ~/.android/adbkey
// does a computer: pairing adds its public key to the phone's list of
// allowed keys, and connecting proves it holds the private key. Keep it,
// private to the app, for as long as it should stay paired.
type Key struct {
	rsa  *rsa.PrivateKey
	name string
}

// NewKey returns a new key; name is how the phone lists it under paired
// devices, such as "Sona".
func NewKey(name string) (*Key, error) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return &Key{rsa: k, name: name}, nil
}

// MarshalKey encodes k, with its name, as PEM.
func (k *Key) Marshal() ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(k.rsa)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Headers: map[string]string{"Name": k.name}, Bytes: der}), nil
}

// ParseKey decodes a key encoded by Marshal.
func ParseKey(b []byte) (*Key, error) {
	block, _ := pem.Decode(b)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("wireless: not a PEM private key")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	r, ok := k.(*rsa.PrivateKey)
	if !ok || r.N.BitLen() != 2048 {
		return nil, errors.New("wireless: not a 2048-bit RSA key")
	}
	return &Key{rsa: r, name: block.Headers["Name"]}, nil
}

// adbPublicKey is the key as adb writes it in adbkey.pub and adb_keys:
// Android's RSAPublicKey structure in base64, then the key's name.
func (k *Key) adbPublicKey() string {
	const words = 64 // 2048 bits
	n := k.rsa.N
	b := make([]byte, 0, 4+4+256+256+4)
	b = binary.LittleEndian.AppendUint32(b, words)
	// n0inv = -1/n mod 2^32.
	r32 := new(big.Int).Lsh(big.NewInt(1), 32)
	n0inv := new(big.Int).ModInverse(new(big.Int).Mod(n, r32), r32)
	n0inv.Sub(r32, n0inv)
	b = binary.LittleEndian.AppendUint32(b, uint32(n0inv.Uint64()))
	b = append(b, littleEndian(n, 256)...)
	// rr = (2^2048)^2 mod n.
	rr := new(big.Int).Exp(big.NewInt(2), big.NewInt(4096), n)
	b = append(b, littleEndian(rr, 256)...)
	b = binary.LittleEndian.AppendUint32(b, uint32(k.rsa.E))
	name := k.name
	if name == "" {
		name = "unknown"
	}
	return base64.StdEncoding.EncodeToString(b) + " " + name
}

func littleEndian(x *big.Int, size int) []byte {
	be := x.FillBytes(make([]byte, size))
	for i, j := 0, len(be)-1; i < j; i, j = i+1, j-1 {
		be[i], be[j] = be[j], be[i]
	}
	return be
}

// certificate is a self-signed certificate for k, which adb presents in
// TLS: the phone checks its public key, not who signed it.
func (k *Key) certificate() (tls.Certificate, error) {
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Adb", Organization: []string{"Android"}},
		NotBefore:             time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              time.Date(2050, 1, 1, 0, 0, 0, 0, time.UTC),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.rsa.PublicKey, k.rsa)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k.rsa}, nil
}
