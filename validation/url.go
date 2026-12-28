// Package validation checks user input.
package validation

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

const (
	// MaxURLLength is the longest accepted URL, in characters.
	MaxURLLength = 2048
	// MinCustomCodeLen is the shortest accepted custom short code.
	MinCustomCodeLen = 3
	// MaxCustomCodeLen is the longest accepted custom short code (fits VARCHAR(16)).
	MaxCustomCodeLen = 16
)

var reservedCodes = map[string]struct{}{
	"health":  {},
	"ready":   {},
	"metrics": {},
	"api":     {},
	"debug":   {},
}

// ValidateURL checks that raw is an acceptable redirect target.
// baseURL is the service's own public URL; targets on its host are rejected.
func ValidateURL(raw, baseURL string) error {
	if raw == "" {
		return errors.New("url is required")
	}
	if len(raw) > MaxURLLength {
		return errors.New("url is too long")
	}
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b <= 0x20 || b == 0x7f {
			return errors.New("url must not contain whitespace or control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("url is malformed")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("url scheme must be http or https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return errors.New("url must have a host")
	}
	if b, err := url.Parse(baseURL); err == nil && b.Host != "" &&
		strings.EqualFold(canonicalHostPort(u), canonicalHostPort(b)) {
		return errors.New("url must not point to this service")
	}
	return nil
}

// canonicalHostPort returns host:port with default http/https ports normalized
// so http://example.com:80 and http://example.com compare equal.
func canonicalHostPort(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	if port == "" {
		return host
	}
	return net.JoinHostPort(host, port)
}

// ValidateCustomCode checks that code is a valid custom alias and does not
// collide with reserved top-level service routes.
func ValidateCustomCode(code string) error {
	if len(code) < MinCustomCodeLen || len(code) > MaxCustomCodeLen {
		return errors.New("custom_code must be between 3 and 16 characters")
	}
	for i := 0; i < len(code); i++ {
		b := code[i]
		isAlphaNum := (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		if !isAlphaNum && b != '-' && b != '_' {
			return errors.New("custom_code may only contain letters, digits, hyphens, and underscores")
		}
	}
	if _, reserved := reservedCodes[strings.ToLower(code)]; reserved {
		return errors.New("custom_code is reserved")
	}
	return nil
}
