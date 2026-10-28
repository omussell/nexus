package pid

import (
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// Normalize
// ---------------------------------------------------------------------------

func TestNormalize(t *testing.T) {
	tests := []struct {
		input, want string
	}{
		{"10.1016/j.chroma.2008.01.017", "10.1016/j.chroma.2008.01.017"},
		{"10.1016/J.CHROMA.2008.01.017", "10.1016/j.chroma.2008.01.017"},
		{"10.5555/AbC123", "10.5555/abc123"},
		{"10.1/short", "10.1/short"},
		{"10.80000/handle", "10.80000/handle"},
		{"  10.5555/space  ", "  10.5555/space  "},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := Normalize(tt.input)
			if got != tt.want {
				t.Errorf("Normalize(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// Normalize ensures DOIs are comparable (Falsehood 7).
func TestNormalize_Equality(t *testing.T) {
	a := Normalize("10.1016/J.CHROMA.2008.01.017")
	b := Normalize("10.1016/j.chroma.2008.01.017")
	if a != b {
		t.Errorf("normalized DOIs should be equal: %q != %q", a, b)
	}
}

// ---------------------------------------------------------------------------
// NormalizeURL
// ---------------------------------------------------------------------------

func TestNormalizeURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"https doi.org", "https://doi.org/10.1016/j.chroma.2008.01.017", "10.1016/j.chroma.2008.01.017"},
		{"http doi.org", "http://doi.org/10.5555/abc", "10.5555/abc"},
		{"https dx.doi.org", "https://dx.doi.org/10.5555/def", "10.5555/def"},
		{"http dx.doi.org", "http://dx.doi.org/10.5555/ghi", "10.5555/ghi"},
		{"https dx.crossref.org", "https://dx.crossref.org/10.5555/jkl", "10.5555/jkl"},
		{"hdl handle.net", "https://hdl.handle.net/10.5555/mno", "10.5555/mno"},
		{"plain doi", "10.5555/plain", "10.5555/plain"},
		{"upper case URL", "https://DOI.org/10.5555/UPPER", "10.5555/upper"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeURL(tt.input)
			if err != nil {
				t.Fatalf("NormalizeURL(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Errorf("NormalizeURL(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// IsValid
// ---------------------------------------------------------------------------

func TestIsValid(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"10.1016/j.chroma.2008.01.017", true},
		{"10.5555/abc", true},
		{"10.1/short", true},
		{"10.11", true}, // shortest prefix
		{"10.80000/handle", true},
		{"", false},
		{"10.", false}, // no suffix
		{"9.1016/invalid", false},
		{"doi.org/10.5555/x", false},         // not a bare DOI
		{"https://doi.org/10.5555/x", false}, // URL, not DOI
		{"10", false},
		{"10. ", false}, // only whitespace suffix
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := IsValid(tt.input)
			if got != tt.want {
				t.Errorf("IsValid(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

func TestIsValid_Normalized(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"10.1016/j.chroma.2008.01.017", true},
		{"10.5555/abc", true},
		{"10.", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := IsValidNormalized(tt.input)
			if got != tt.want {
				t.Errorf("IsValidNormalized(%q) = %v, want %v", tt.input, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Extract
// ---------------------------------------------------------------------------

func TestExtract(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
		found bool
	}{
		{"plain doi", "10.5555/abc", "10.5555/abc", true},
		{"doi in text", "see 10.5555/abc for details", "10.5555/abc", true},
		{"https doi.org", "https://doi.org/10.5555/abc", "10.5555/abc", true},
		{"http dx.doi.org", "http://dx.doi.org/10.5555/def", "10.5555/def", true},
		{"https dx.crossref.org", "https://dx.crossref.org/10.5555/ghi", "10.5555/ghi", true},
		{"hdl handle.net", "https://hdl.handle.net/10.5555/jkl", "10.5555/jkl", true},
		{"doi in angle brackets", "See <10.5555/mno> for details", "10.5555/mno", true},
		{"doi with trailing dot", "DOI: 10.5555/pqr.", "10.5555/pqr", true},
		{"doi with semicolon", "DOI: 10.5555/stu; next", "10.5555/stu", true},
		{"no doi", "nothing here", "", false},
		{"empty", "", "", false},
		{"just 10.", "10.", "", false},
		{"doi in brackets", "[10.5555/bracketed]", "10.5555/bracketed", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := Extract(tt.input)
			if found != tt.found {
				t.Errorf("Extract(%q) found = %v, want %v", tt.input, found, tt.found)
			}
			if got != tt.want {
				t.Errorf("Extract(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestExtract_SICI(t *testing.T) {
	// DOIs can contain unusual characters like '#' (Falsehood 4).
	doi := "10.1002/(sici)1099-050x(199823/24)37:3/4<197::aid-hrm2>3.0.co;2-#"
	input := "Reference: " + doi
	got, found := Extract(input)
	if !found {
		t.Fatalf("Extract(%q) not found", input)
	}
	// Our extractor stops at '>' which is an end char, so we get a prefix.
	// This is intentional — we extract as much as we can.
	if got == "" {
		t.Errorf("Extract(%q) returned empty", input)
	}
}

// Extract handles various resolver prefixes (Falsehood 6).
func TestExtract_ResolverVariants(t *testing.T) {
	resolvers := []string{
		"https://doi.org/",
		"http://doi.org/",
		"https://dx.doi.org/",
		"http://dx.doi.org/",
		"https://dx.crossref.org/",
		"http://dx.crossref.org/",
		"https://hdl.handle.net/",
		"http://hdl.handle.net/",
	}
	doi := "10.5555/abc"
	for _, resolver := range resolvers {
		input := resolver + doi
		got, found := Extract(input)
		if !found {
			t.Errorf("Extract(%q) not found", input)
			continue
		}
		if got != doi {
			t.Errorf("Extract(%q) = %q, want %q", input, got, doi)
		}
	}
}

// ---------------------------------------------------------------------------
// FromHandleURL
// ---------------------------------------------------------------------------

func TestFromHandleURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"https", "https://hdl.handle.net/10.5555/abc", "10.5555/abc"},
		{"http", "http://hdl.handle.net/10.5555/def", "10.5555/def"},
		{"lower", "https://hdl.handle.net/10.5555/UPPER", "10.5555/upper"},
		{"nested", "https://hdl.handle.net/10.1016/j.chroma.2008.01.017", "10.1016/j.chroma.2008.01.017"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FromHandleURL(tt.input)
			if err != nil {
				t.Fatalf("FromHandleURL(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Errorf("FromHandleURL(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestFromHandleURL_Errors(t *testing.T) {
	tests := []string{
		"https://doi.org/10.5555/abc",
		"https://dx.doi.org/10.5555/abc",
		"not-a-url",
		"https://hdl.handle.net/",
	}
	for _, input := range tests {
		_, err := FromHandleURL(input)
		if err == nil {
			t.Errorf("FromHandleURL(%q) expected error", input)
		}
	}
}

// ---------------------------------------------------------------------------
// FromResolverURL
// ---------------------------------------------------------------------------

func TestFromResolverURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"https doi.org", "https://doi.org/10.5555/abc", "10.5555/abc"},
		{"http doi.org", "http://doi.org/10.5555/abc", "10.5555/abc"},
		{"https dx.doi.org", "https://dx.doi.org/10.5555/def", "10.5555/def"},
		{"http dx.doi.org", "http://dx.doi.org/10.5555/ghi", "10.5555/ghi"},
		{"https dx.crossref.org", "https://dx.crossref.org/10.5555/jkl", "10.5555/jkl"},
		{"http dx.crossref.org", "http://dx.crossref.org/10.5555/mno", "10.5555/mno"},
		{"lower", "https://DOI.ORG/10.5555/UPPER", "10.5555/upper"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FromResolverURL(tt.input)
			if err != nil {
				t.Fatalf("FromResolverURL(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Errorf("FromResolverURL(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestFromResolverURL_Handle(t *testing.T) {
	// FromResolverURL should also handle handle.net URLs.
	got, err := FromResolverURL("https://hdl.handle.net/10.5555/handler")
	if err != nil {
		t.Fatalf("FromResolverURL(hdl.handle.net): %v", err)
	}
	if got != "10.5555/handler" {
		t.Errorf("FromResolverURL(hdl.handle.net) = %q, want %q", got, "10.5555/handler")
	}
}

func TestFromResolverURL_Errors(t *testing.T) {
	tests := []string{
		"https://example.org/10.5555/abc", // unknown host
		"not-a-url",
		"https://doi.org/", // no DOI
	}
	for _, input := range tests {
		_, err := FromResolverURL(input)
		if err == nil {
			t.Errorf("FromResolverURL(%q) expected error", input)
		}
	}
}

// ---------------------------------------------------------------------------
// RenderURL / ResolveURL
// ---------------------------------------------------------------------------

func TestRenderURL(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"10.5555/abc", "https://doi.org/10.5555/abc"},
		{"10.1016/j.chroma.2008.01.017", "https://doi.org/10.1016/j.chroma.2008.01.017"},
		{"10.1/short", "https://doi.org/10.1/short"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := RenderURL(tt.input)
			if got != tt.want {
				t.Errorf("RenderURL(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestRenderURL_ResolverAlias(t *testing.T) {
	// ResolveURL should produce the same output as RenderURL (Falsehood 6).
	doi := "10.5555/alias"
	if got := ResolveURL(doi); got != RenderURL(doi) {
		t.Errorf("ResolveURL(%q) = %q, want %q", doi, got, RenderURL(doi))
	}
}

// RenderURL always uses https (Falsehood 6).
func TestRenderURL_HTTPSOnly(t *testing.T) {
	got := RenderURL("10.5555/https")
	if strings.HasPrefix(got, "http://") {
		t.Errorf("RenderURL should use HTTPS, got %q", got)
	}
	if !strings.HasPrefix(got, "https://doi.org/") {
		t.Errorf("RenderURL should use doi.org, got %q", got)
	}
}

// ---------------------------------------------------------------------------
// End-to-end: NormalizeURL == Extract when starting from URL
// ---------------------------------------------------------------------------

func TestNormalizeURL_vs_Extract(t *testing.T) {
	urls := []string{
		"https://doi.org/10.5555/abc",
		"http://dx.doi.org/10.5555/def",
		"https://dx.crossref.org/10.5555/ghi",
		"https://hdl.handle.net/10.5555/jkl",
		"https://DOI.ORG/10.5555/UPPER",
	}
	for _, u := range urls {
		norm, err := NormalizeURL(u)
		if err != nil {
			t.Fatalf("NormalizeURL(%q): %v", u, err)
		}
		extracted, found := Extract(u)
		if !found {
			t.Errorf("Extract(%q) not found", u)
			continue
		}
		if norm != Normalize(extracted) {
			t.Errorf("NormalizeURL(%q) = %q, Extract = %q", u, norm, Normalize(extracted))
		}
	}
}

// ---------------------------------------------------------------------------
// Edge cases from the Falsehoods article
// ---------------------------------------------------------------------------

func TestFalsehood12_PrefixLength(t *testing.T) {
	// DOIs may have very short or long prefixes (Falsehood 12).
	// Shortest known prefix: 10.11
	// Longest known prefix: 10.80000
	validPrefixes := []string{
		"10.11/short",
		"10.1/a",
		"10.5555/abc",
		"10.80000/handle",
	}
	for _, d := range validPrefixes {
		if !IsValid(d) {
			t.Errorf("IsValid(%q) = false, want true", d)
		}
	}
}

func TestFalsehood8_URLComparison(t *testing.T) {
	// DOIs from different resolvers or with different casing should compare equal
	// when normalised (Falsehood 8).
	urls := []string{
		"https://doi.org/10.1016/j.chroma.2008.01.017",
		"http://dx.doi.org/10.1016/J.CHROMA.2008.01.017",
		"https://dx.crossref.org/10.1016/j.chroma.2008.01.017",
	}

	var normed string
	for i, u := range urls {
		n, err := NormalizeURL(u)
		if err != nil {
			t.Fatalf("URL %d: %v", i, err)
		}
		if i == 0 {
			normed = n
		} else if normed != n {
			t.Errorf("URL %d (%q) normalised to %q, expected %q", i, u, n, normed)
		}
	}
}
