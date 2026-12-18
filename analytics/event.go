package analytics

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
	"unicode/utf8"
)

// MaxUserAgentLen is the longest user agent stored, in bytes.
const MaxUserAgentLen = 256

// Click is one redirect event.
type Click struct {
	Code      string
	ClickedAt time.Time
	UserAgent string // at most MaxUserAgentLen bytes, valid UTF-8 boundary
	IPHash    string
}

// NewClick builds a Click, truncating the user agent to MaxUserAgentLen bytes.
func NewClick(code, userAgent, ipHash string, at time.Time) Click {
	return Click{Code: code, ClickedAt: at, UserAgent: truncate(userAgent, MaxUserAgentLen), IPHash: ipHash}
}

// truncate cuts s to at most n bytes without splitting a UTF-8 character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// HashIP returns the hex SHA-256 of salt + ip.
func HashIP(ip, salt string) string {
	var stack [128]byte // avoids a heap allocation for the input in the common case
	sum := sha256.Sum256(append(append(stack[:0], salt...), ip...))
	return hex.EncodeToString(sum[:])
}
