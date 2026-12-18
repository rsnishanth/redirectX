// Package shortcode generates random base62 short codes.
package shortcode

import (
	"crypto/rand"
	"errors"
)

// DefaultLength is the standard short code length.
const DefaultLength = 7

const (
	charset = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	// maxByte is the largest multiple of len(charset) that fits in a byte.
	// Random bytes >= maxByte are rejected so every character is equally likely.
	maxByte = 256 - 256%len(charset)
)

// Generate returns a random base62 code of the given length.
func Generate(length int) (string, error) {
	if length <= 0 {
		return "", errors.New("shortcode: length must be positive")
	}
	out := make([]byte, 0, length)
	buf := make([]byte, length+length/4+4)
	for len(out) < length {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if int(b) >= maxByte {
				continue
			}
			out = append(out, charset[int(b)%len(charset)])
			if len(out) == length {
				break
			}
		}
	}
	return string(out), nil
}
