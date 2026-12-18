package validation

import (
	"strings"
	"testing"
)

func TestValidateURL(t *testing.T) {
	const base = "http://localhost:8080"
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"valid http", "http://example.com/path?q=1", false},
		{"valid https", "https://example.com", false},
		{"same host different port", "http://localhost:3000/x", false},
		{"empty", "", true},
		{"too long", "https://example.com/" + strings.Repeat("a", MaxURLLength), true},
		{"exactly max length", "https://example.com/" + strings.Repeat("a", MaxURLLength-20), false},
		{"unparseable", "http://exa mple.com", true},
		{"bad scheme ftp", "ftp://example.com", true},
		{"bad scheme javascript", "javascript:alert(1)", true},
		{"no scheme", "example.com", true},
		{"empty host", "http://", true},
		{"empty host with path", "https:///path", true},
		{"self host", "http://localhost:8080/abc", true},
		{"self host mixed case", "http://LocalHost:8080/abc", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateURL(tt.raw, base)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateURL(%q) error = %v, wantErr %v", tt.raw, err, tt.wantErr)
			}
		})
	}
}
