package match

import (
	"sort"
	"testing"
)

func TestNormalizeUppercaseAccents(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"ÁVILA", "avila"},
		{"SÃO PAULO", "sao paulo"},
		{"ÜNIVERSITÉ", "universite"},
		{"ávila", "avila"},
		{"ÆON", "æon"}, // the rune map cannot express "ae"; æ is kept, not mapped to 'c'
	}
	for _, tt := range tests {
		if got := New(tt.input).Normalized(); got != tt.want {
			t.Errorf("Normalized(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestFindCountriesDeterministic(t *testing.T) {
	input := New("research between Germany and France")
	first := FindCountries(input.Original(), embeddedCountries, input)
	if len(first) < 2 {
		t.Fatalf("expected at least 2 country codes, got %v", first)
	}
	for i := 0; i < 10; i++ {
		got := FindCountries(input.Original(), embeddedCountries, input)
		if !sort.StringsAreSorted(got) {
			t.Fatalf("codes not sorted: %v", got)
		}
		if len(got) != len(first) {
			t.Fatalf("code count varied across runs: %v then %v", first, got)
		}
		for j := range got {
			if got[j] != first[j] {
				t.Fatalf("codes varied across runs: %v then %v", first, got)
			}
		}
	}
}

func TestPartialRatioUTF8(t *testing.T) {
	if s := PartialRatio("Universität Potsdam", "Potsdam"); s != 100 {
		t.Errorf("PartialRatio = %v, want 100", s)
	}
	al := FindPartialRatioAlignment("Universität Potsdam", "Potsdam")
	if al.Score != 100 {
		t.Errorf("alignment score = %v, want 100", al.Score)
	}
	// Coordinates are rune offsets within source: "Potsdam" starts at rune
	// 12 (Ü and ä each take two bytes).
	if al.SrcStart != 12 || al.SrcEnd != 19 {
		t.Errorf("SrcStart/SrcEnd = %d/%d, want 12/19", al.SrcStart, al.SrcEnd)
	}
}
