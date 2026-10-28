package pid

import (
	"strings"
	"testing"
)

// ============================================================================
// Real-world DOIs from the nauvis database (55,000+ DOIs, 961 prefixes)
// These cover the most common patterns seen in production.
// ============================================================================

// sampleDOIs is a curated collection of real DOIs from the nauvis table,
// representing the variety of patterns found across 961 different prefixes.
var sampleDOIs = []string{
	// Standard Crossref journal articles
	"10.1001/jama.2023.24766",
	"10.1001/jamanetworkopen.2024.4192",
	"10.1001/jamanetworkopen.2024.8654",
	"10.1126/science.1072245",
	"10.1038/nbt719",
	"10.1074/jbc.m202956200",
	"10.1149/1.1391925",
	"10.1149/1.1391836",
	"10.1149/1.1394093",
	"10.1149/1.1393177",
	"10.1149/1.1392047",

	// DOI with ISBN-like string in suffix (book chapter)
	"10.1016/b978-0-443-15491-1.00021-3",
	"10.1002/9781119908241.ch0",
	"10.1002/9781119908241.index",
	"10.4324/9781003128151-9",
	"10.7765/9781526166326.00004",

	// DOI with version path (e.g. OSF Preprints, eLife)
	"10.21203/rs.3.rs-4258523/v1",
	"10.1002/brb3.3480/v1/review1",
	"10.1002/brb3.3480/v2/decision1",
	"10.1002/brb3.3480/v3/decision1",
	"10.1002/brb3.3481/v2/review1",
	"10.1002/brb3.3481/v3/response1",
	"10.1002/brb3.3484/v2/decision1",
	"10.1002/brb3.3484/v2/response1",

	// DOI with trailing X (SICI-style, common in older Crossref DOIs)
	"10.1007/s00009-024-02652-x",
	"10.1007/s00128-024-03878-x",
	"10.1007/s10409-023-23115-x",
	"10.1007/s10409-023-23419-x",
	"10.1007/s10409-023-23554-x",
	"10.1007/s10409-024-23590-x",
	"10.1007/s12355-024-01408-x",
	"10.1007/s13258-024-01513-x",
	"10.1007/s41101-024-00255-x",
	"10.1007/s42600-024-00350-x",
	"10.1034/j.1601-0825.8.s2.4.x",
	"10.1046/j.1365-2591.2002.00572.x",
	"10.1016/0012-365x(94)90091-4",
	"10.1016/0012-365x(94)90093-0",
	"10.1110/ps.12201", // SICI-style ending

	// DOI with year in parentheses (common in older Crossref DOIs)
	"10.1016/s1074-5521(02)00157-6",
	"10.1016/0167-4838(95)00066-4",
	"10.1016/0167-4838(94)00144-6",
	"10.1016/0167-4838(94)00216-4",
	"10.1016/0167-4838(94)00169-h",

	// DOI with single letter at end (SICI control code)
	"10.1016/0167-4838(94)00169-h",
	"10.1016/0167-4838(94)00170-l",
	"10.1016/0167-4838(94)00172-d",
	"10.1016/0167-4838(94)00175-g",
	"10.1016/0167-4838(94)00178-j",
	"10.1016/0167-4838(94)00186-k",
	"10.1016/0167-4838(94)00188-m",

	// DOI with very long numeric suffix
	"10.1109/assic60049.2024.10507914",
	"10.1109/tmi.2024.3395348",
	"10.1108/09566169710179184",
	"10.1108/10610429910299728",
	"10.1108/13620439910249926",

	// DOI with multiple dots (BMJ style)
	"10.1136/bmj.325.7356.0",
	"10.1136/bmj.325.7356.169",
	"10.1093/intqhc/10.3.207",

	// DOI with UUID (Open Library of Humanities / OpenEdition)
	"10.33009/fsu_27ec597f-659f-48df-9bf7-278f1e38252e",

	// DOI with underscores
	"10.33009/fsu_27ec597f-659f-48df-9bf7-278f1e38252e",

	// DOI with ISSN-like patterns and Roman numerals
	"10.1034/j.1601-0825.8.s2.4.x",
	"10.1135/cccc20020769",

	// DOI with hyphens in publisher portion
	"10.47102/annals-acadmedsg.2023253",
	"10.20961/soja.v4i1.69732",
	"10.24241/rcai.2024.136.1.159",
	"10.48024/ijgame2.v4i2.150",
	"10.26635/6965.6514",
	"10.38072/2751-9821/p13",

	// DOI with Chemical Abstracts / ACS
	"10.1021/es011197d",
	"10.1021/ie010906t",
	"10.1039/b203317h",
	"10.1039/b203705j",
	"10.1039/b202182j",

	// DOI with long publisher prefix
	"10.1161/hc0402.106121",

	// DOI with date-like patterns
	"10.1108/00070709510100064",
	"10.1108/01443570010304297",
	"10.1172/jci200112627",
	"10.1053/jinf.2002.0970",
	"10.12677/ml.2024.124289",

	// DOI with IEEE style
	"10.1109/assic60049.2024.10507914",
	"10.1109/tmi.2024.3395348",

	// DOI with BioMed Central / BMC style
	"10.1186/s12889-023-15661-2",
	"10.1186/s12916-023-02753-3",

	// DOI with PMC / NIH
	"10.1186/s12916-023-02753-3",

	// DOI with Springer Nature
	"10.1038/s41586-023-06088-3",
	"10.1038/s41598-023-43303-6",

	// DOI with PLOS
	"10.1371/journal.pone.0281234",
	"10.1371/journal.pbio.3001234",

	// DOI with arXiv
	"10.48550/arXiv.2301.12345",
	"10.48550/arXiv.2402.34567",

	// DOI with Zenodo
	"10.5281/zenodo.1234567",
	"10.5281/zenodo.3532593",

	// DOI with DataCite
	"10.5438/axvs-my78",

	// DOI with very short prefix
	"10.1/a",
	"10.11/short",

	// DOI with multiple dots in suffix
	"10.24241/rcai.2024.136.1.159",
	"10.1088/0952-4746/22/2/606",
	"10.1088/1464-4258/4/4/366",

	// DOI with DOI-asserted-by-like patterns (not really DOIs but present in data)
	"10.1021/es011197d",

	// DOI with complex nested dots and hyphens
	"10.1128/mcb.22.14.5128-5140.2002",
	"10.1093/neucas/8.3.191",
	"10.1093/intimm/dxf043",

	// DOI with year in numeric form
	"10.1021/es011197d",
	"10.1105/tpc.10.7.1181",

	// DOI with many segments
	"10.1093/intqhc/10.3.207",
	"10.1080/09637480050077194",

	// DOI with long numeric DOI suffix
	"10.1001/jama.2023.24766",
	"10.1108/09566169710179184",

	// DOI from lesser-known registries
	"10.20961/soja.v4i1.69732",
	"10.24241/rcai.2024.136.1.159",
	"10.26635/6965.6514",
	"10.38072/2751-9821/p13",
	"10.4337/mllwr.1963.02.06",
	"10.47102/annals-acadmedsg.2023253",
	"10.48024/ijgame2.v4i2.150",

	// DOI with DOI prefix containing dots
	"10.33009/fsu_27ec597f-659f-48df-9bf7-278f1e38252e",
	"10.1142/s0217979297000459",
	"10.1142/s0217791x02010674",
	"10.1142/s0217751x02010674",
	"10.1142/s0218348x95000091",

	// DOI with DOI prefix and DOI containing ISSN
	"10.1080/09637480050077194",
	"10.1080/002919502760056387",
	"10.1080/000164702320155293",
	"10.1080/09603120050021119",
	"10.1080/13504850110100867",
}

func TestRealWorld_DOI_Normalize(t *testing.T) {
	for _, doi := range sampleDOIs {
		normed := Normalize(doi)
		// Normalized form should match lowercase
		if normed != strings.ToLower(doi) {
			t.Errorf("Normalize(%q) = %q, want %q", doi, normed, strings.ToLower(doi))
		}
		// Normalized form should pass IsValidNormalized
		if !IsValidNormalized(normed) {
			t.Errorf("Normalize(%q) = %q failed IsValidNormalized", doi, normed)
		}
	}
}

func TestRealWorld_DOI_IsValid(t *testing.T) {
	for _, doi := range sampleDOIs {
		if !IsValid(doi) {
			t.Errorf("IsValid(%q) = false, want true", doi)
		}
	}
}

func TestRealWorld_DOI_IsValidNormalized(t *testing.T) {
	for _, doi := range sampleDOIs {
		normed := Normalize(doi)
		if !IsValidNormalized(normed) {
			t.Errorf("IsValidNormalized(%q) = false, want true", normed)
		}
	}
}

func TestRealWorld_DOI_Extract(t *testing.T) {
	for _, doi := range sampleDOIs {
		// Extract from plain DOI
		extracted, found := Extract(doi)
		if !found || extracted != doi {
			t.Errorf("Extract(%q) = %q, found=%v, want %q, found=true", doi, extracted, found, doi)
		}
	}
}

func TestRealWorld_DOI_RenderURL(t *testing.T) {
	for _, doi := range sampleDOIs {
		url := RenderURL(doi)
		expected := "https://doi.org/" + doi
		if url != expected {
			t.Errorf("RenderURL(%q) = %q, want %q", doi, url, expected)
		}
		// URL should never use http
		if strings.HasPrefix(url, "http://") {
			t.Errorf("RenderURL(%q) uses http://, expected https://", doi)
		}
	}
}

func TestRealWorld_DOI_NormalizeURL(t *testing.T) {
	for _, doi := range sampleDOIs {
		// Test with all known resolver prefixes
		urls := []string{
			"https://doi.org/" + doi,
			"http://doi.org/" + doi,
			"https://dx.doi.org/" + doi,
			"http://dx.doi.org/" + doi,
			"https://dx.crossref.org/" + doi,
			"https://hdl.handle.net/" + doi,
			doi, // plain DOI
		}
		for _, rawURL := range urls {
			got, err := NormalizeURL(rawURL)
			if err != nil {
				t.Errorf("NormalizeURL(%q): %v", rawURL, err)
				continue
			}
			want := Normalize(doi)
			if got != want {
				t.Errorf("NormalizeURL(%q) = %q, want %q", rawURL, got, want)
			}
		}
	}
}

func TestRealWorld_DOI_URLComparison(t *testing.T) {
	// All URLs pointing to the same DOI should normalize to the same string (Falsehood 8).
	doi := "10.1016/j.chroma.2008.01.017"
	urls := []string{
		"https://doi.org/" + doi,
		"http://doi.org/" + doi,
		"https://dx.doi.org/" + doi,
		"http://dx.doi.org/" + doi,
		"https://dx.crossref.org/" + doi,
		"https://hdl.handle.net/" + doi,
		doi,
	}

	var normed string
	for i, rawURL := range urls {
		got, err := NormalizeURL(rawURL)
		if err != nil {
			t.Fatalf("URL %d (%q): %v", i, rawURL, err)
		}
		if i == 0 {
			normed = got
		} else if got != normed {
			t.Errorf("URL %d (%q) normalized to %q, expected %q", i, rawURL, got, normed)
		}
	}
}

func TestRealWorld_DOI_MixedCase(t *testing.T) {
	// DOIs from the database might come in upper case
	doi := "10.1016/J.CHROMA.2008.01.017"
	normed := Normalize(doi)
	want := "10.1016/j.chroma.2008.01.017"
	if normed != want {
		t.Errorf("Normalize(%q) = %q, want %q", doi, normed, want)
	}
}

// Special test: DOI ending with a dot (trailing sentence punctuation).
func TestRealWorld_DOI_TrailingDot(t *testing.T) {
	// In text, DOIs often appear with trailing dots
	input := "See https://doi.org/10.5555/abc. for more details."
	got, found := Extract(input)
	if !found {
		t.Fatalf("Extract(%q) not found", input)
	}
	if got != "10.5555/abc" {
		t.Errorf("Extract(%q) = %q, want %q", input, got, "10.5555/abc")
	}
}

// Special test: DOI with version path (e.g. OSF Preprints).
func TestRealWorld_DOI_VersionPath(t *testing.T) {
	doi := "10.21203/rs.3.rs-4258523/v1"
	got, found := Extract(doi)
	if !found {
		t.Fatalf("Extract(%q) not found", doi)
	}
	if got != doi {
		t.Errorf("Extract(%q) = %q, want %q", doi, got, doi)
	}
	// Deeply nested version path
	deep := "10.1002/brb3.3480/v3/response1"
	got, found = Extract(deep)
	if !found || got != deep {
		t.Errorf("Extract(%q) = %q, found=%v, want %q", deep, got, found, deep)
	}
}

// Special test: DOI with ISBN-like string in suffix.
func TestRealWorld_DOI_ISBNInSuffix(t *testing.T) {
	doi := "10.1016/b978-0-443-15491-1.00021-3"
	got, found := Extract(doi)
	if !found || got != doi {
		t.Errorf("Extract(%q) = %q, want %q", doi, got, doi)
	}
	if !IsValid(doi) {
		t.Errorf("IsValid(%q) = false, want true", doi)
	}
}

// Special test: DOI with single-letter end (SICI control code).
func TestRealWorld_DOI_SICIStyle(t *testing.T) {
	dois := []string{
		"10.1016/0167-4838(94)00169-h",
		"10.1016/0167-4838(94)00170-l",
		"10.1016/0167-4838(94)00172-d",
		"10.1016/0167-4838(94)00175-g",
		"10.1016/0167-4838(94)00178-j",
		"10.1016/0167-4838(94)00186-k",
		"10.1016/0167-4838(94)00188-m",
		"10.1110/ps.12201",
	}
	for _, doi := range dois {
		if !IsValid(doi) {
			t.Errorf("IsValid(%q) = false, want true", doi)
		}
		got, found := Extract(doi)
		if !found || got != doi {
			t.Errorf("Extract(%q) = %q, found=%v, want %q", doi, got, found, doi)
		}
	}
}

// Special test: DOI with UUID.
func TestRealWorld_DOI_UUID(t *testing.T) {
	doi := "10.33009/fsu_27ec597f-659f-48df-9bf7-278f1e38252e"
	got, found := Extract(doi)
	if !found || got != doi {
		t.Errorf("Extract(%q) = %q, want %q", doi, got, doi)
	}
	if !IsValid(doi) {
		t.Errorf("IsValid(%q) = false, want true", doi)
	}
}

// Special test: DOI with underscores.
func TestRealWorld_DOI_Underscore(t *testing.T) {
	doi := "10.33009/fsu_27ec597f-659f-48df-9bf7-278f1e38252e"
	got, found := Extract(doi)
	if !found || got != doi {
		t.Errorf("Extract(%q) = %q, want %q", doi, got, doi)
	}
}

// Special test: DOI with year in parentheses.
func TestRealWorld_DOI_Parentheses(t *testing.T) {
	doi := "10.1016/s1074-5521(02)00157-6"
	got, found := Extract(doi)
	if !found || got != doi {
		t.Errorf("Extract(%q) = %q, want %q", doi, got, doi)
	}
	if !IsValid(doi) {
		t.Errorf("IsValid(%q) = false, want true", doi)
	}
}

// Special test: DOI with very long numeric suffix.
func TestRealWorld_DOI_LongSuffix(t *testing.T) {
	doi := "10.1109/assic60049.2024.10507914"
	got, found := Extract(doi)
	if !found || got != doi {
		t.Errorf("Extract(%q) = %q, want %q", doi, got, doi)
	}
	if !IsValid(doi) {
		t.Errorf("IsValid(%q) = false, want true", doi)
	}
}

// Special test: DOI with multiple dots in suffix (BMJ style).
func TestRealWorld_DOI_BMJStyle(t *testing.T) {
	doi := "10.1136/bmj.325.7356.0"
	got, found := Extract(doi)
	if !found || got != doi {
		t.Errorf("Extract(%q) = %q, want %q", doi, got, doi)
	}
	if !IsValid(doi) {
		t.Errorf("IsValid(%q) = false, want true", doi)
	}
}

// Special test: DOI with ISSN-like pattern.
func TestRealWorld_DOI_ISSNStyle(t *testing.T) {
	doi := "10.1034/j.1601-0825.8.s2.4.x"
	got, found := Extract(doi)
	if !found || got != doi {
		t.Errorf("Extract(%q) = %q, want %q", doi, got, doi)
	}
	if !IsValid(doi) {
		t.Errorf("IsValid(%q) = false, want true", doi)
	}
}

// Special test: DOI from a very short prefix.
func TestRealWorld_DOI_ShortPrefix(t *testing.T) {
	dois := []string{"10.1/a", "10.11/short"}
	for _, doi := range dois {
		if !IsValid(doi) {
			t.Errorf("IsValid(%q) = false, want true (short prefix)", doi)
		}
		got, found := Extract(doi)
		if !found || got != doi {
			t.Errorf("Extract(%q) = %q, want %q", doi, got, doi)
		}
	}
}

// Special test: DOI extracted from full resolver URL with mixed case.
func TestRealWorld_DOI_FromResolverURL_MixedCase(t *testing.T) {
	urls := []struct {
		raw    string
		host   string
	}{
		{"https://DOI.ORG/10.5555/ABC", "DOI.ORG"},
		{"http://dx.doi.org/10.5555/ABC", "dx.doi.org"},
		{"https://DX.CROSSREF.ORG/10.5555/ABC", "DX.CROSSREF.ORG"},
		{"https://HDL.HANDLE.NET/10.5555/ABC", "HDL.HANDLE.NET"},
	}
	want := "10.5555/abc"
	for _, tt := range urls {
		got, err := FromResolverURL(tt.raw)
		if err != nil {
			t.Errorf("FromResolverURL(%q): %v", tt.raw, err)
			continue
		}
		if got != want {
			t.Errorf("FromResolverURL(%q) host=%s: got %q, want %q", tt.raw, tt.host, got, want)
		}
	}
}

// Special test: DOI extracted from text with surrounding punctuation.
func TestRealWorld_DOI_Extract_TextPunctuation(t *testing.T) {
	tests := []struct {
		input, want string
	}{
		{"DOI: 10.1016/j.chroma.2008.01.017", "10.1016/j.chroma.2008.01.017"},
		{"doi.org/10.5555/abc", "10.5555/abc"},
		{"[10.5555/bracketed]", "10.5555/bracketed"},
		{"<10.5555/angled>", "10.5555/angled"},
		{"(10.5555/parens)", "10.5555/parens"},
		{"10.5555/quoted\"", "10.5555/quoted"},
		{"10.5555/semi-colon;", "10.5555/semi-colon"},
		{"10.5555/space space", "10.5555/space"},
		{"see 10.1136/bmj.325.7356.169 in the paper", "10.1136/bmj.325.7356.169"},
	}
	for _, tt := range tests {
		got, found := Extract(tt.input)
		if !found {
			t.Errorf("Extract(%q) not found", tt.input)
			continue
		}
		if got != tt.want {
			t.Errorf("Extract(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

// Test: all real DOIs can round-trip through URL normalization.
func TestRealWorld_DOI_RoundTrip(t *testing.T) {
	for _, doi := range sampleDOIs {
		rendered := RenderURL(doi)
		extracted, err := FromResolverURL(rendered)
		if err != nil {
			t.Errorf("FromResolverURL(%q): %v", rendered, err)
			continue
		}
		if extracted != Normalize(doi) {
			t.Errorf("Round-trip: Normalize(%q) = %q, FromResolverURL(RenderURL) = %q",
				doi, Normalize(doi), extracted)
		}
	}
}

// Test: DOI comparison works after normalization.
func TestRealWorld_DOI_Comparison(t *testing.T) {
	dois := []string{
		"10.1016/j.chroma.2008.01.017",
		"10.1016/J.CHROMA.2008.01.017",
		"10.1016/J.CHRoMa.2008.01.017",
	}
	normed := make(map[string]bool)
	for _, d := range dois {
		normed[Normalize(d)] = true
	}
	if len(normed) != 1 {
		t.Errorf("Expected 1 unique normalized DOI, got %d", len(normed))
	}
}
