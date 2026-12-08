package proto

import (
	"crypto/rand"
	"math/big"
)

// randString replaces go2rtc's core.RandString so this package stays free of
// the engine's core package. base 62 keeps the same alphabet the cloud API
// expects for deviceId.
func randString(n int, base int) string {
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if base <= 0 || base > len(alphabet) {
		base = len(alphabet)
	}
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(base)))
		if err != nil {
			out[i] = alphabet[0]
			continue
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out)
}
