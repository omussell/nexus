// Package citations matches the reference lists of nauvis records against
// the paper corpus held in the same DuckDB database, producing citation
// edges (citing paper -> cited paper) without relying on any precomputed
// counts.
//
// A reference carrying a DOI is an exact edge when the target is in the
// corpus. Everything else is matched by title: reference strings are blocked
// against an inverted index of corpus title tokens, candidates are scored
// with fuzzy title similarity, author agreement corroborates weaker matches,
// and year disagreement vetoes them.
package citations

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/nexus/vulcanus/internal/match"
)

// Matching methods recorded on a Match.
const (
	MethodDOI   = "doi"
	MethodTitle = "title"
)

const (
	// titleScoreThreshold is the minimum fuzzy similarity between a corpus
	// title and a reference string for a fuzzy match to be considered.
	titleScoreThreshold = 88.0
	// highScoreThreshold accepts a match on title similarity alone, without
	// author corroboration.
	highScoreThreshold = 96.0
	// minTextTokens is the shortest reference string (in word tokens)
	// eligible for fuzzy matching; shorter fragments — truncated
	// article-titles and the like — match too many titles by accident.
	minTextTokens = 3
	// minTitleRunes is the shortest normalised title eligible for fuzzy
	// matching; shorter titles occur in too many references by accident.
	minTitleRunes = 10
	// maxTokenPostings skips index tokens shared by too many papers to be
	// discriminative.
	maxTokenPostings = 500
	// maxCandidates caps the number of candidates scored per reference.
	maxCandidates = 100
)

// Paper is one corpus record available for citation.
type Paper struct {
	DOI    string // lower-cased
	Title  string // raw title, normalised at index build
	Year   int    // 0 when unknown
	Author string // first author family name, raw
}

// Reference is one parsed entry from a record's reference list.
type Reference struct {
	DOI    string // direct DOI when the reference carries one, lower-cased
	Text   string // unstructured string or article-title
	Year   int    // 0 when unknown
	Author string // first author family name when the reference is structured
}

// Match is one citation edge produced for a reference.
type Match struct {
	CitedDOI   string
	Reference  string
	Method     string
	Confidence float64
}

// Index is the in-memory corpus index used for candidate generation.
type Index struct {
	papers  []Paper
	titles  []string // normalised titles, parallel to papers
	byDOI   map[string]int
	byToken map[string][]int
}

// NewIndex builds the corpus index from papers. Papers with an empty DOI are
// skipped; titles shorter than minTitleRunes are indexed for direct-DOI edges
// only (never fuzzy candidates).
func NewIndex(papers []Paper) *Index {
	ix := &Index{
		byDOI:   make(map[string]int, len(papers)),
		byToken: make(map[string][]int),
	}
	for _, p := range papers {
		if p.DOI == "" {
			continue
		}
		if _, ok := ix.byDOI[p.DOI]; ok {
			continue
		}
		idx := len(ix.papers)
		ix.papers = append(ix.papers, p)
		ix.titles = append(ix.titles, match.New(p.Title).Normalized())
		ix.byDOI[p.DOI] = idx
	}

	postings := make(map[string][]int)
	for idx, title := range ix.titles {
		if len([]rune(title)) < minTitleRunes {
			continue
		}
		seen := make(map[string]bool)
		for _, tok := range tokens(title) {
			if seen[tok] {
				continue
			}
			seen[tok] = true
			postings[tok] = append(postings[tok], idx)
		}
	}
	for tok, list := range postings {
		if len(list) <= maxTokenPostings {
			ix.byToken[tok] = list
		}
	}
	return ix
}

// Papers returns the number of papers in the index.
func (ix *Index) Papers() int {
	return len(ix.papers)
}

// MatchReference returns the best match for one reference, or nil when the
// reference cannot be matched to the corpus.
func (ix *Index) MatchReference(ref Reference) *Match {
	if ref.DOI != "" {
		idx, ok := ix.byDOI[strings.ToLower(ref.DOI)]
		if !ok {
			return nil
		}
		return &Match{
			CitedDOI:   ix.papers[idx].DOI,
			Reference:  strings.ToLower(ref.DOI),
			Method:     MethodDOI,
			Confidence: 100.0,
		}
	}

	text := strings.TrimSpace(ref.Text)
	if text == "" {
		return nil
	}
	refNorm := match.New(text).Normalized()
	if len(tokens(refNorm)) < minTextTokens {
		return nil
	}
	refYear := ref.Year
	if refYear == 0 {
		refYear = YearIn(text)
	}
	refAuthor := firstWord(match.New(ref.Author).Normalized())

	candidates := ix.candidates(refNorm)
	if len(candidates) == 0 {
		return nil
	}

	bestIdx := -1
	bestScore := 0.0
	for _, idx := range candidates {
		p := ix.papers[idx]
		if p.Year > 0 && refYear > 0 && p.Year != refYear {
			continue
		}
		score := match.PartialRatio(ix.titles[idx], refNorm)
		if score < titleScoreThreshold {
			continue
		}
		authorMatch := p.Author != "" && refAuthor != "" &&
			(strings.Contains(refAuthor, p.Author) || strings.Contains(p.Author, refAuthor))
		// A matching year is too common to corroborate on its own: only
		// author agreement (or a very high title score) carries a weaker
		// title match.
		if score < highScoreThreshold && !authorMatch {
			continue
		}
		if bestIdx == -1 || score > bestScore || (score == bestScore && idx < bestIdx) {
			bestIdx = idx
			bestScore = score
		}
	}
	if bestIdx == -1 {
		return nil
	}
	return &Match{
		CitedDOI:   ix.papers[bestIdx].DOI,
		Reference:  text,
		Method:     MethodTitle,
		Confidence: bestScore,
	}
}

// candidates returns the corpus papers sharing a discriminative title token
// with the reference, capped at maxCandidates.
func (ix *Index) candidates(refNorm string) []int {
	seen := make(map[int]bool)
	var out []int
	for _, tok := range tokens(refNorm) {
		for _, idx := range ix.byToken[tok] {
			if !seen[idx] {
				seen[idx] = true
				out = append(out, idx)
				if len(out) >= maxCandidates {
					return out
				}
			}
		}
	}
	return out
}

// yearPattern finds a four-digit publication year in a reference string.
var yearPattern = regexp.MustCompile(`(?:^|\D)(1[89]\d{2}|20\d{2})(\D|$)`)

// YearIn returns the first four-digit year in s, or 0 when there is none.
func YearIn(s string) int {
	m := yearPattern.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	y := 0
	for _, r := range m[1] {
		y = y*10 + int(r-'0')
	}
	return y
}

// tokens returns the normalised word tokens of s (runs of letters and
// digits, at least three runes).
func tokens(s string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() >= 3 {
			out = append(out, cur.String())
		}
		cur.Reset()
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return out
}

// firstWord returns the first whitespace-separated word of s.
func firstWord(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}
