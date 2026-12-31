// Package pid provides identifier handling utilities for the Nexus systems:
// DOIs and ROR identifiers.
//
// DOIs are [Digital Object Identifiers][doi], ISO 26324 identifiers used across
// many domains — not just scholarly works.  They are opaque identifiers that
// should be compared case-insensitively and stored in normalised form.
//
// Key design decisions
//
//   - Normalize() trims and lower-cases DOIs for comparison and storage (Falsehood 7).
//   - Extract() pulls DOIs from URLs, text, and mixed input (Falsehoods 6, 8).
//   - IsValid() gives a rough check without being too strict (Falsehood 13).
//   - RenderURL() always uses https://doi.org/ (Falsehood 6).
//   - No code assumes prefix length, structure, or ownership from the prefix
//     (Falsehoods 2, 4, 12).
//
// [Research Organization Registry][ror] identifiers are the opposite: their
// format is fully specified, so NormalizeRORURL() renders the preferred
// https://ror.org/<id> form from any accepted input and IsValidROR() checks
// the documented pattern plus the generator's checksum.
//
// The library is based on the observations in
//
//	Falsehoods Programmers Believe About DOIs
//	https://pardalotus.tech/posts/2024-10-02-falsehoods-programmers-believe-about-dois/
//
// [doi]: https://doi.org/10.5281/zenodo.3532593
// [ror]: https://ror.readme.io/docs/identifier
package pid

//go:generate go run golang.org/x/tools/cmd/goimports@latest -w .

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// ---------------------------------------------------------------------------
// Normalisation
// ---------------------------------------------------------------------------

// Normalize returns the trimmed, lower-case form of doi suitable for
// comparison and storage.  DOIs are case-insensitive (Falsehood 7), and
// surrounding whitespace is a data-entry artefact rather than part of the
// identifier.
func Normalize(doi string) string {
	return strings.ToLower(strings.TrimSpace(doi))
}

// NormalizeURL returns the logical DOI extracted and lower-cased from a
// DOI URL.  It handles doi.org, dx.doi.org, dx.crossref.org, and handle.net
// resolver/proxy patterns.
func NormalizeURL(rawURL string) (string, error) {
	normalized := strings.TrimSpace(strings.ToLower(rawURL))

	// Could be a plain DOI string, not a URL.
	// Check against known resolver prefixes first.
	prefixes := []string{
		"https://doi.org/",
		"http://doi.org/",
		"https://dx.doi.org/",
		"http://dx.doi.org/",
		"https://dx.crossref.org/",
		"http://dx.crossref.org/",
		"https://hdl.handle.net/",
		"http://hdl.handle.net/",
	}

	for _, prefix := range prefixes {
		if strings.HasPrefix(normalized, prefix) {
			remaining := strings.TrimPrefix(normalized, prefix)
			// Percent-encoded characters are decoded so the logical DOI is
			// recovered (Falsehood 8 — DOIs may contain characters that
			// require URL encoding, e.g. %2F for "/").
			if decoded, err := url.PathUnescape(remaining); err == nil {
				remaining = decoded
			}
			if doi, ok := extractDOI(remaining); ok {
				return doi, nil
			}
			return "", &urlParseError{rawURL, "no DOI found after resolver prefix"}
		}
	}

	// Try parsing as a URL.
	u, err := url.Parse(normalized)
	if err == nil && u.Path != "" {
		if doi, ok := extractDOI(strings.TrimLeft(u.Path, "/")); ok {
			return doi, nil
		}
	}

	// Treat the whole string as a DOI if it looks like one.
	if IsValid(normalized) {
		return normalized, nil
	}
	return "", &urlParseError{rawURL, "not a DOI or DOI URL"}
}

// ---------------------------------------------------------------------------
// Validation
// ---------------------------------------------------------------------------

// IsValid reports whether doi looks like a DOI.  The check is deliberately
// liberal: it only verifies the prefix pattern "10." followed by at least one
// non-whitespace character (Falsehood 12 — prefix length is unbounded).
//
// A more thorough check would resolve the DOI against the Handle system.
func IsValid(doi string) bool {
	trimmed := strings.TrimSpace(doi)
	if trimmed == "" {
		return false
	}
	// DOIs start with "10." (Falsehood 15 — technically always starts with 10.)
	if !strings.HasPrefix(trimmed, "10.") {
		return false
	}
	// Must have a non-whitespace suffix after the prefix.
	suffix := strings.TrimSpace(trimmed[3:])
	return len(suffix) > 0
}

// IsValidNormalized is like IsValid but expects the DOI to already be
// normalised (lower-cased).
func IsValidNormalized(doi string) bool {
	if doi == "" {
		return false
	}
	if !strings.HasPrefix(doi, "10.") {
		return false
	}
	suffix := strings.TrimSpace(doi[3:])
	return len(suffix) > 0
}

// ---------------------------------------------------------------------------
// Extraction
// ---------------------------------------------------------------------------

// Extract returns the first DOI found in input.  It searches for the common
// DOI pattern 10.xxxxxxxx and returns the longest match.  If no DOI is found,
// it returns ("", false).
//
// This is deliberately liberal in what it accepts (Falsehood 13).
func Extract(input string) (string, bool) {
	input = strings.TrimSpace(input)

	// List of known resolver prefixes.
	prefixes := []string{
		"https://doi.org/",
		"http://doi.org/",
		"https://dx.doi.org/",
		"http://dx.doi.org/",
		"https://dx.crossref.org/",
		"http://dx.crossref.org/",
		"https://hdl.handle.net/",
		"http://hdl.handle.net/",
	}

	// First, try stripping a known resolver prefix from the start.
	for _, pfx := range prefixes {
		if strings.HasPrefix(input, pfx) {
			remaining := input[len(pfx):]
			// Percent-encoded characters are decoded so the logical DOI is
			// recovered (Falsehood 8).
			if decoded, err := url.PathUnescape(remaining); err == nil {
				remaining = decoded
			}
			if doi, ok := extractDOI(remaining); ok {
				return doi, true
			}
		}
	}

	// If no prefix matched, scan for DOI pattern anywhere in the input.
	// We look for "10." and then extract from there.
	idx := strings.Index(input, "10.")
	if idx >= 0 {
		// Try from this position
		if doi, ok := extractDOI(input[idx:]); ok {
			return doi, true
		}
	}

	return "", false
}

// extractDOI extracts a DOI from the start of s.  Returns the DOI and whether
// a match was found.
func extractDOI(s string) (string, bool) {
	// DOI is "10." followed by a handle (any printable characters until
	// whitespace, delimiter, or end of string).
	if len(s) < 3 || s[:3] != "10." {
		return "", false
	}

	i := 3
	for i < len(s) {
		r := rune(s[i])
		// DOI may contain any printable Unicode character (Falsehood 8).
		// Dots are common in DOIs (e.g. 10.1016/j.chroma.2008.01.017).
		// Stop only at whitespace or truly terminating delimiters.
		if unicode.IsSpace(r) || isDOIEndChar(r) {
			break
		}
		i++
	}

	if i > 3 {
		result := s[:i]
		// Strip trailing dots — at the end of a DOI in text, a final dot
		// is almost always sentence punctuation rather than part of the
		// DOI itself.
		result = strings.TrimRight(result, ".")
		// Strip trailing unmatched closing brackets/parens — these are
		// typically wrapping punctuation in prose, e.g. "(10.5555/abc)".
		// DOIs that legitimately contain ')' always have it balanced
		// (e.g. 10.1016/s1074-5521(02)00157-6), so a lone trailing )
		// can be safely stripped.
		for strings.HasSuffix(result, ")") || strings.HasSuffix(result, "]") || strings.HasSuffix(result, ">") {
			result = result[:len(result)-1]
		}
		if result != "" && strings.HasPrefix(result, "10.") {
			return result, true
		}
	}
	return "", false
}

// isDOIEndChar reports whether r terminates a DOI string.
func isDOIEndChar(r rune) bool {
	// These characters typically terminate a DOI in text or URLs.
	// Deliberately NOT including '(', ')', '.', '<', '>', '%', or '#':
	// DOIs commonly contain them (e.g. 10.1016/0167-4838(94)00169-h,
	// legacy SICI DOIs, or a literal '%'). Trailing wrapping punctuation
	// (')', ']', '>') is stripped by extractDOI instead, so angle
	// brackets around a DOI in prose still work.
	switch r {
	case '\t', '\n', '\r',
		'?', '{', '}', '|',
		'"', '\'', ';',
		'$', '^', '&', '*',
		'~', '`', '\\',
		'[', ']':
		return true
	default:
		return false
	}
}

// ---------------------------------------------------------------------------
// URL parsing
// ---------------------------------------------------------------------------

// FromHandleURL parses a Handle proxy URL and returns the logical DOI.
// Accepts https://hdl.handle.net/<doi>, http://hdl.handle.net/<doi>.
func FromHandleURL(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	if !strings.Contains(strings.ToLower(u.Host), "hdl.handle.net") {
		return "", &urlParseError{rawURL, "not a handle.net URL"}
	}
	doi, ok := extractDOI(strings.TrimLeft(u.Path, "/"))
	if !ok {
		return "", &urlParseError{rawURL, "no DOI path found"}
	}
	return Normalize(doi), nil
}

// FromResolverURL parses a DOI resolver URL and returns the logical DOI.
// Accepts doi.org, dx.doi.org, dx.crossref.org, and handle.net URLs.
func FromResolverURL(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}

	host := strings.ToLower(u.Host)

	candidates := []string{
		"doi.org",
		"dx.doi.org",
		"dx.crossref.org",
	}

	isResolver := false
	for _, c := range candidates {
		if host == c || strings.HasSuffix(host, "."+c) {
			isResolver = true
			break
		}
	}

	// Also delegate handle.net to FromHandleURL.
	if strings.Contains(host, "hdl.handle.net") {
		return FromHandleURL(rawURL)
	}

	if !isResolver {
		return "", &urlParseError{rawURL, "unknown resolver host"}
	}

	doi, ok := extractDOI(strings.TrimLeft(u.Path, "/"))
	if !ok {
		// Also try the full path with "doi/" prefix.
		if strings.HasPrefix(u.Path, "/doi/") {
			doi, ok = extractDOI(u.Path[5:])
		}
	}
	if !ok {
		return "", &urlParseError{rawURL, "no DOI path found"}
	}
	return Normalize(doi), nil
}

// ---------------------------------------------------------------------------
// URL rendering
// ---------------------------------------------------------------------------

// RenderURL returns the canonical display URL for a DOI using https://doi.org/
// (Falsehood 6).  The doi parameter should already be normalised (lower-cased).
func RenderURL(doi string) string {
	return "https://doi.org/" + doi
}

// ResolveURL builds a resolver URL for the given DOI.  This is equivalent to
// RenderURL but uses a different name to convey intent (resolving vs.
// displaying).
func ResolveURL(doi string) string {
	return RenderURL(doi)
}

// ---------------------------------------------------------------------------
// ROR identifiers
// ---------------------------------------------------------------------------

// rorIDRe matches the unique string of a ROR identifier: a leading zero, then
// 6 characters of base 32 Crockford (lower-case letters or digits, excluding
// "i", "l", "o", "u"), then 2 concluding digits — the pattern from
// https://ror.readme.io/docs/identifier.
var rorIDRe = regexp.MustCompile(`^0[a-hj-km-np-tv-z0-9]{6}[0-9]{2}$`)

// crockfordAlphabet is the base 32 Crockford alphabet, lower-cased, in the
// order the ROR generator encodes with: 0-9, then A-Z excluding I, L, O, U.
const crockfordAlphabet = "0123456789abcdefghjkmnpqrstvwxyz"

// IsValidROR reports whether id is a valid ROR unique string: the documented
// pattern plus the ISO/IEC 7064 checksum the ROR generator computes over the
// identifier's first 7 characters.  Every identifier in the ROR registry
// passes both checks.  The bare unique string is expected, not the URL form;
// input is trimmed and lower-cased first.
func IsValidROR(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	if !rorIDRe.MatchString(id) {
		return false
	}
	n := 0
	for i := 1; i < 7; i++ {
		n = n*32 + strings.IndexByte(crockfordAlphabet, id[i])
	}
	checksum := int(id[7]-'0')*10 + int(id[8]-'0')
	return 98-((n*100)%97) == checksum
}

// NormalizeRORURL returns the preferred form of a ROR identifier — the full
// URL https://ror.org/<id> — from any form the ROR API recognizes: the full
// URL, ror.org/<id>, or the bare unique string.  It fails when the input is
// not a valid ROR identifier (see IsValidROR).
func NormalizeRORURL(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimPrefix(s, "ror.org/")
	s = strings.Trim(s, "/")
	if !IsValidROR(s) {
		return "", &urlParseError{raw, "not a ROR identifier"}
	}
	return "https://ror.org/" + s, nil
}

// ---------------------------------------------------------------------------
// Error types
// ---------------------------------------------------------------------------

// urlParseError describes why a URL could not be parsed as a DOI.
type urlParseError struct {
	url string
	msg string
}

func (e *urlParseError) Error() string {
	return "pid: " + e.msg + " (" + e.url + ")"
}
