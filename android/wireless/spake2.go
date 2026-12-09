package wireless

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/big"

	"filippo.io/edwards25519"
)

// SPAKE2 over Ed25519, as BoringSSL implements it (spake25519.cc), which
// adb's pairing uses. Only what pairing needs: the client is Alice, the
// phone Bob.

// The points M and N, from BoringSSL: hashes of "edwards25519 point
// generation seed (M)" and "(N)" decoded as points. They aren't in the
// prime-order subgroup, so they are multiplied by unreduced scalars.
var spakeM, spakeN = mustPoint("5ada7e4bf6ddd9adb6626d32131c6b5c51a1e347a3478f53cfcf441b88eed12e"),
	mustPoint("10e3df0ae37d8e7a99b5fe74b44672103dbddcbd06af680d71329a11693bc778")

// order is l, the order of Ed25519's prime-order subgroup.
var order, _ = new(big.Int).SetString("7237005577332262213973186563042994240857116359379907606001950938285454250989", 10)

func mustPoint(h string) *edwards25519.Point {
	b, err := hex.DecodeString(h)
	if err != nil {
		panic(err)
	}
	p, err := new(edwards25519.Point).SetBytes(b)
	if err != nil {
		panic(err)
	}
	return p
}

type spakeRole int

const (
	alice spakeRole = iota
	bob
)

type spake2 struct {
	role              spakeRole
	myName, theirName []byte
	private           *edwards25519.Scalar // x; the private key is 8x
	passwordScalar    *big.Int
	passwordHash      [64]byte
	myMsg             [32]byte
}

func newSpake2(role spakeRole, myName, theirName, password []byte) (*spake2, error) {
	s := &spake2{role: role, myName: myName, theirName: theirName}
	var r [64]byte
	if _, err := rand.Read(r[:]); err != nil {
		return nil, err
	}
	var err error
	if s.private, err = new(edwards25519.Scalar).SetUniformBytes(r[:]); err != nil {
		return nil, err
	}
	// P = 8x·G: BoringSSL multiplies its scalar by the cofactor.
	P := new(edwards25519.Point).ScalarBaseMult(s.private)
	P.MultByCofactor(P)

	s.passwordHash = sha512.Sum512(password)
	w, err := new(edwards25519.Scalar).SetUniformBytes(s.passwordHash[:])
	if err != nil {
		return nil, err
	}
	// BoringSSL adds multiples of l to make the password scalar a
	// multiple of eight. M and N have small-order parts, so this changes
	// the mask, and must be copied exactly.
	ws := leToInt(w.Bytes())
	l := new(big.Int).Set(order)
	for bit := uint(0); bit < 3; bit++ {
		if ws.Bit(int(bit)) == 1 {
			ws.Add(ws, l)
		}
		l.Lsh(l, 1)
	}
	s.passwordScalar = ws

	mask := mulInt(s.myPoint(), ws)
	copy(s.myMsg[:], new(edwards25519.Point).Add(P, mask).Bytes())
	return s, nil
}

func (s *spake2) myPoint() *edwards25519.Point {
	if s.role == alice {
		return spakeM
	}
	return spakeN
}

func (s *spake2) theirPoint() *edwards25519.Point {
	if s.role == alice {
		return spakeN
	}
	return spakeM
}

// process returns the 64-byte key from the peer's message.
func (s *spake2) process(theirMsg []byte) ([]byte, error) {
	if len(theirMsg) != 32 {
		return nil, errors.New("wireless: the SPAKE2 message isn't 32 bytes")
	}
	Q, err := new(edwards25519.Point).SetBytes(theirMsg)
	if err != nil {
		return nil, errors.New("wireless: the SPAKE2 message isn't a point")
	}
	Q.Subtract(Q, mulInt(s.theirPoint(), s.passwordScalar))
	// 8x·Q = x·(8Q).
	Q.MultByCofactor(Q)
	shared := new(edwards25519.Point).ScalarMult(s.private, Q).Bytes()

	h := sha512.New()
	put := func(b []byte) {
		var n [8]byte
		binary.LittleEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	if s.role == alice {
		put(s.myName)
		put(s.theirName)
		put(s.myMsg[:])
		put(theirMsg)
	} else {
		put(s.theirName)
		put(s.myName)
		put(theirMsg)
		put(s.myMsg[:])
	}
	put(shared)
	put(s.passwordHash[:])
	return h.Sum(nil), nil
}

// mulInt returns k·p for any k ≥ 0, unlike Point.ScalarMult, which takes
// k mod l and so drops the small-order part of p's multiple.
func mulInt(p *edwards25519.Point, k *big.Int) *edwards25519.Point {
	acc := edwards25519.NewIdentityPoint()
	for i := k.BitLen() - 1; i >= 0; i-- {
		acc.Add(acc, acc)
		if k.Bit(i) == 1 {
			acc.Add(acc, p)
		}
	}
	return acc
}

func leToInt(b []byte) *big.Int {
	be := make([]byte, len(b))
	for i := range b {
		be[len(b)-1-i] = b[i]
	}
	return new(big.Int).SetBytes(be)
}
