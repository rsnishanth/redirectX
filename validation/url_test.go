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
		{"leading space", " https://example.com", true},
		{"trailing space", "https://example.com ", true},
		{"control char crlf", "https://example.com/a\r\nb", true},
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

func TestValidateURLCanonicalDefaultPorts(t *testing.T) {
	if err := ValidateURL("https://rx.example.com:443/abc", "https://rx.example.com"); err == nil {
		t.Error("expected https default port 443 to match baseURL")
	}
	if err := ValidateURL("http://rx.example.com:80/abc", "http://rx.example.com"); err == nil {
		t.Error("expected http default port 80 to match baseURL")
	}
	if err := ValidateURL("https://rx.example.com:8443/abc", "https://rx.example.com"); err != nil {
		t.Errorf("different port should be allowed, got %v", err)
	}
}

func TestValidateCustomCode(t *testing.T) {
	tests := []struct {
		name    string
		code    string
		wantErr bool
	}{
		{"valid simple", "docs", false},
		{"valid mixed", "Go-Docs_2026", false},
		{"min length", "abc", false},
		{"max length", "1234567890abcdef", false},
		{"too short", "ab", true},
		{"too long", "1234567890abcdefg", true},
		{"invalid slash", "a/b", true},
		{"invalid space", "my link", true},
		{"reserved health", "health", true},
		{"reserved HEALTH uppercase", "HEALTH", true},
		{"reserved ready", "ready", true},
		{"reserved metrics", "metrics", true},
		{"reserved api", "api", true},
		{"reserved debug", "debug", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateCustomCode(tt.code)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateCustomCode(%q) error = %v, wantErr %v", tt.code, err, tt.wantErr)
			}
		})
	}
}
