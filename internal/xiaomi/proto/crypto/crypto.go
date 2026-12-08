// Vendored from github.com/AlexxIT/go2rtc (MIT) at e220416fd477324be6d4e85491b1b2903a8bf4ee
// plus the CamDeck engine patch (MIT, github.com/lovemelong1/CamDeck).
// Only the client layer is kept: no go2rtc core, no producers.
package crypto

import (
	"crypto/rand"
	"encoding/hex"
	"errors"

	"golang.org/x/crypto/chacha20"
	"golang.org/x/crypto/nacl/box"
)

func GenerateKey() ([]byte, []byte, error) {
	public, private, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	return public[:], private[:], err
}

func CalcSharedKey(devicePublicB64, clientPrivateB64 string) ([]byte, error) {
	var sharedKey, publicKey, privateKey [32]byte
	if _, err := hex.Decode(publicKey[:], []byte(devicePublicB64)); err != nil {
		return nil, err
	}
	if _, err := hex.Decode(privateKey[:], []byte(clientPrivateB64)); err != nil {
		return nil, err
	}
	box.Precompute(&sharedKey, &publicKey, &privateKey)
	return sharedKey[:], nil
}

func Encode(src, key32 []byte) ([]byte, error) {
	dst := make([]byte, len(src)+8)

	if _, err := rand.Read(dst[:8]); err != nil {
		return nil, err
	}

	var nonce12 [12]byte
	copy(nonce12[4:], dst[:8])

	c, err := chacha20.NewUnauthenticatedCipher(key32, nonce12[:])
	if err != nil {
		return nil, err
	}

	c.XORKeyStream(dst[8:], src)

	return dst, nil
}

func Decode(src, key32 []byte) ([]byte, error) {
	if len(src) < 8 {
		return nil, errors.New("crypto: payload too short")
	}
	return DecodeNonce(src[8:], src[:8], key32)
}

// DecodeInPlace decrypts src[8:] in place using src[:8] as the nonce, avoiding a full-frame allocation per packet.
func DecodeInPlace(src, key32 []byte) ([]byte, error) {
	if len(src) < 8 {
		return nil, errors.New("crypto: payload too short")
	}
	var nonce12 [12]byte
	copy(nonce12[4:], src[:8])

	c, err := chacha20.NewUnauthenticatedCipher(key32, nonce12[:])
	if err != nil {
		return nil, err
	}

	plain := src[8:]
	c.XORKeyStream(plain, plain)
	return plain, nil
}

func DecodeNonce(src, nonce8, key32 []byte) ([]byte, error) {
	var nonce12 [12]byte
	copy(nonce12[4:], nonce8)

	c, err := chacha20.NewUnauthenticatedCipher(key32, nonce12[:])
	if err != nil {
		return nil, err
	}

	dst := make([]byte, len(src))
	c.XORKeyStream(dst, src)

	return dst, nil
}
