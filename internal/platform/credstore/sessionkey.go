package credstore

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"math/big"
)

// dhSharedSecretSize is the size in bytes of the RFC 2409 second Oakley group
// modulus. Secret Service hashes this fixed-width form of the Diffie-Hellman
// shared secret; math/big's Bytes drops leading zero bytes, which would derive
// a different AES key from the daemon's about once in 256 sessions.
const dhSharedSecretSize = 128

var (
	// dhPrime is the RFC 2409 second Oakley group (1024-bit MODP) prime, the
	// same group the Secret Service uses.
	dhPrime, _ = new(big.Int).SetString("FFFFFFFFFFFFFFFFC90FDAA22168C234C4C6628B80DC1CD129024E088A67CC74020BBEA63B139B22514A08798E3404DDEF9519B3CD3A431B302B0A6DF25F14374FE1356D6D51C245E485B576625E7EC6F44C42E9A637ED6B0BFF5CB6F406B7EDEE386BFB5A899FA5AE9F24117C4B1FE649286651ECE65381FFFFFFFFFFFFFFFF", 16)
	// dhGenerator is the group generator.
	dhGenerator = big.NewInt(2)
	// dhOne is the lower bound excluded by the public-value check.
	dhOne = big.NewInt(1)
	// dhPrimeMinusOne is the upper bound excluded by the public-value check.
	dhPrimeMinusOne = new(big.Int).Sub(dhPrime, dhOne)
)

// newDHKeypair returns a Diffie-Hellman keypair on the RFC 2409 second Oakley
// group. The private value is uniform in [1, p-2] and the public value is
// g^private mod p.
func newDHKeypair(random io.Reader) (private, public *big.Int, err error) {
	for {
		private, err = rand.Int(random, dhPrimeMinusOne)
		if err != nil {
			return nil, nil, err
		}
		if private.Sign() > 0 {
			break
		}
	}
	public = new(big.Int).Exp(dhGenerator, private, dhPrime)
	return private, public, nil
}

// dhAESKey derives the 16-byte AES key of a DH-AES session from the peer's
// public value and our private value. The shared secret is written into a
// fixed 128-byte, big-endian buffer before hashing: that is the form the
// Secret Service daemon uses, while dropping leading zero bytes would make the
// two sides disagree on the key about once in 256 sessions. The buffer is
// cleared before it goes out of scope.
func dhAESKey(theirPublic, private *big.Int) ([]byte, error) {
	if theirPublic.Cmp(dhOne) <= 0 || theirPublic.Cmp(dhPrimeMinusOne) >= 0 {
		return nil, errors.New("credential store: DH public value out of range")
	}

	shared := new(big.Int).Exp(theirPublic, private, dhPrime)
	secret := make([]byte, dhSharedSecretSize)
	shared.FillBytes(secret)

	key, err := hkdf.Key(sha256.New, secret, nil, "", 16)
	clear(secret)
	if err != nil {
		return nil, err
	}
	return key, nil
}
