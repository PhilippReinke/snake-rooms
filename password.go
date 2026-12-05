package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
)

// derivePassword is PBKDF2-HMAC-SHA256 with a 32-byte output.
// Room passwords are salted and kept only for the life of the process.
func derivePassword(password, salt []byte, iterations int) []byte {
	input := make([]byte, len(salt)+4)
	copy(input, salt)
	binary.BigEndian.PutUint32(input[len(salt):], 1)
	mac := hmac.New(sha256.New, password)
	mac.Write(input)
	u := mac.Sum(nil)
	result := append([]byte(nil), u...)
	for i := 1; i < iterations; i++ {
		mac.Reset()
		mac.Write(u)
		u = mac.Sum(u[:0])
		for j := range result {
			result[j] ^= u[j]
		}
	}
	return result
}
