package analytics

import (
	"strings"
	"testing"
	"time"
)

func TestHashIP(t *testing.T) {
	a := HashIP("203.0.113.9", "salt1")
	if a != HashIP("203.0.113.9", "salt1") {
		t.Error("not deterministic")
	}
	if a == HashIP("203.0.113.9", "salt2") {
		t.Error("hash does not depend on salt")
	}
	if a == HashIP("203.0.113.10", "salt1") {
		t.Error("hash does not depend on ip")
	}
	if strings.Contains(a, "203.0.113.9") || a == "203.0.113.9" {
		t.Error("raw IP leaked")
	}
	if len(a) != 64 {
		t.Errorf("len = %d, want 64 hex chars", len(a))
	}
}

func TestNewClickTruncatesUserAgent(t *testing.T) {
	c := NewClick("abc", strings.Repeat("a", 1000), "h", time.Now())
	if len(c.UserAgent) != MaxUserAgentLen {
		t.Errorf("len = %d", len(c.UserAgent))
	}
	// 3-byte runes: cut must not split one.
	c = NewClick("abc", strings.Repeat("\u20ac", 200), "h", time.Now())
	if len(c.UserAgent) > MaxUserAgentLen || len(c.UserAgent)%3 != 0 {
		t.Errorf("bad truncation, len = %d", len(c.UserAgent))
	}
}
