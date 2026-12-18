package shortcode

import (
	"strings"
	"testing"
)

func TestGenerateLength(t *testing.T) {
	for _, n := range []int{1, 7, 16, 100} {
		got, err := Generate(n)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != n {
			t.Errorf("len = %d, want %d", len(got), n)
		}
	}
	if _, err := Generate(0); err == nil {
		t.Error("expected error for length 0")
	}
}

func TestGenerateCharset(t *testing.T) {
	for i := 0; i < 1000; i++ {
		got, err := Generate(DefaultLength)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range got {
			if !strings.ContainsRune(charset, r) {
				t.Fatalf("unexpected character %q in %q", r, got)
			}
		}
	}
}

// TestGenerateUniform runs a chi-square test over character frequencies.
// With 61 degrees of freedom, 110 is beyond the p=0.0003 critical value.
func TestGenerateUniform(t *testing.T) {
	const codes = 100000
	counts := make(map[rune]int)
	for i := 0; i < codes; i++ {
		got, err := Generate(DefaultLength)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range got {
			counts[r]++
		}
	}
	total := codes * DefaultLength
	expected := float64(total) / float64(len(charset))
	var chi float64
	for _, r := range charset {
		d := float64(counts[r]) - expected
		chi += d * d / expected
	}
	if chi > 110 {
		t.Errorf("chi-square = %.1f, distribution looks non-uniform", chi)
	}
}
