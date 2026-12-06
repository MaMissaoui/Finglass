package credstore

import (
	"bytes"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"math/big"
	"testing"
)

// TestDHKeypairsAgree checks that both sides of the exchange derive the same
// 16-byte AES key.
func TestDHKeypairsAgree(t *testing.T) {
	privateA, publicA, err := newDHKeypair(rand.Reader)
	if err != nil {
		t.Fatalf("keypair A: %v", err)
	}
	privateB, publicB, err := newDHKeypair(rand.Reader)
	if err != nil {
		t.Fatalf("keypair B: %v", err)
	}

	keyA, err := dhAESKey(publicB, privateA)
	if err != nil {
		t.Fatalf("key A: %v", err)
	}
	keyB, err := dhAESKey(publicA, privateB)
	if err != nil {
		t.Fatalf("key B: %v", err)
	}
	if len(keyA) != 16 {
		t.Fatalf("key length = %d, want 16", len(keyA))
	}
	if !bytes.Equal(keyA, keyB) {
		t.Fatal("the two sides derived different keys")
	}
}

// TestDhAESKeyPadsSharedSecret finds a shared secret with a zero top byte and
// checks that the key hashes its fixed 128-byte big-endian form, not the
// variable-width form that drops leading zeros.
func TestDhAESKeyPadsSharedSecret(t *testing.T) {
	private, ok := new(big.Int).SetString("1234567890abcdef1234567890abcdef", 16)
	if !ok {
		t.Fatal("parse the fixed private value")
	}

	var theirPublic, shared *big.Int
	for y := int64(2); y <= 100000; y++ {
		candidate := big.NewInt(y)
		value := new(big.Int).Exp(candidate, private, dhPrime)
		padded := make([]byte, dhSharedSecretSize)
		value.FillBytes(padded)
		if padded[0] == 0 {
			theirPublic, shared = candidate, value
			break
		}
	}
	if theirPublic == nil {
		t.Fatal("no public value produced a zero top byte in 100000 tries")
	}

	padded := make([]byte, dhSharedSecretSize)
	shared.FillBytes(padded)
	want, err := hkdf.Key(sha256.New, padded, nil, "", 16)
	if err != nil {
		t.Fatalf("expected key: %v", err)
	}
	got, err := dhAESKey(theirPublic, private)
	if err != nil {
		t.Fatalf("dhAESKey: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("dhAESKey did not hash the 128-byte shared secret")
	}

	old, err := hkdf.Key(sha256.New, shared.Bytes(), nil, "", 16)
	if err != nil {
		t.Fatalf("old key: %v", err)
	}
	if bytes.Equal(got, old) {
		t.Fatal("dhAESKey derived the variable-width shared secret")
	}
}

// TestDhAESKeyRejectsInvalidPublicValues checks the public-value range.
func TestDhAESKeyRejectsInvalidPublicValues(t *testing.T) {
	private, _, err := newDHKeypair(rand.Reader)
	if err != nil {
		t.Fatalf("keypair: %v", err)
	}

	tests := []struct {
		name string
		y    *big.Int
	}{
		{"zero", big.NewInt(0)},
		{"one", big.NewInt(1)},
		{"p-1", dhPrimeMinusOne},
		{"p", dhPrime},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := dhAESKey(tt.y, private); err == nil {
				t.Fatal("dhAESKey accepted an out-of-range public value")
			}
		})
	}
}

// TestNewDHKeypairDeterministic checks the private range and the public value
// against a fixed reader.
func TestNewDHKeypairDeterministic(t *testing.T) {
	random := bytes.NewReader(bytes.Repeat([]byte{0x5a}, 512))
	private, public, err := newDHKeypair(random)
	if err != nil {
		t.Fatalf("newDHKeypair: %v", err)
	}
	if private.Sign() <= 0 || private.Cmp(dhPrimeMinusOne) >= 0 {
		t.Fatal("private value is not in [1, p-2]")
	}
	want := new(big.Int).Exp(big.NewInt(2), private, dhPrime)
	if public.Cmp(want) != 0 {
		t.Fatal("public value is not g^private mod p")
	}
}
