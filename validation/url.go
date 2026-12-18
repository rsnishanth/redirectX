// Package validation checks user input.
package validation

import (
	"errors"
	"net/url"
	"strings"
)

// MaxURLLength is the longest accepted URL, in characters.
const MaxURLLength = 2048

// ValidateURL checks that raw is an acceptable redirect target.
// baseURL is the service's own public URL; targets on its host are rejected.
func ValidateURL(raw, baseURL string) error {
	if raw == "" {
		return errors.New("url is required")
	}
	if len(raw) > MaxURLLength {
		return errors.New("url is too long")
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
		strings.EqualFold(u.Host, b.Host) {
		return errors.New("url must not point to this service")
	}
	return nil
}
