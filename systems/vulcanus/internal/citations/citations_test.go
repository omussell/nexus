package citations

import "testing"

func testIndex() *Index {
	return NewIndex([]Paper{
		{DOI: "10.1/a", Title: "New concepts of the pathogenesis of asthma", Year: 2004, Author: "Boucher"},
		{DOI: "10.1/b", Title: "A statistical analysis of citation networks", Year: 1998, Author: "Smith"},
		{DOI: "10.1/c", Title: "Short", Year: 2000, Author: "Jones"}, // too short for fuzzy
		{DOI: "", Title: "No DOI paper", Year: 2001, Author: "Nope"},
	})
}

func TestMatchReferenceByDOI(t *testing.T) {
	ix := testIndex()
	m := ix.MatchReference(Reference{DOI: "10.1/A"})
	if m == nil {
		t.Fatal("doi match = nil, want a match")
	}
	if m.CitedDOI != "10.1/a" || m.Method != MethodDOI || m.Confidence != 100 {
		t.Errorf("match = %+v, want {10.1/a doi 100}", m)
	}
}

func TestMatchReferenceDOINotInCorpus(t *testing.T) {
	ix := testIndex()
	if m := ix.MatchReference(Reference{DOI: "10.9999/outside"}); m != nil {
		t.Errorf("match = %+v, want nil for DOI outside the corpus", m)
	}
}

func TestMatchReferenceByTitleWithAuthor(t *testing.T) {
	ix := testIndex()
	m := ix.MatchReference(Reference{
		Text:   "Boucher RC (2004) New concepts of the pathogenesis of asthma. J Med 10:1-10",
		Author: "Boucher",
		Year:   2004,
	})
	if m == nil {
		t.Fatal("title match = nil, want a match")
	}
	if m.CitedDOI != "10.1/a" || m.Method != MethodTitle {
		t.Errorf("match = %+v, want cited 10.1/a via title", m)
	}
	if m.Confidence < titleScoreThreshold {
		t.Errorf("confidence = %v, want >= %v", m.Confidence, titleScoreThreshold)
	}
}

func TestMatchReferenceYearConflictVetoes(t *testing.T) {
	ix := testIndex()
	// Right title, wrong year: the only corroborating signal is gone and the
	// year conflict must reject it.
	m := ix.MatchReference(Reference{
		Text: "New concepts of the pathogenesis of asthma",
		Year: 1950,
	})
	if m != nil {
		t.Errorf("match = %+v, want nil on year conflict", m)
	}
}

func TestMatchReferenceUnstructuredYear(t *testing.T) {
	ix := testIndex()
	m := ix.MatchReference(Reference{
		Text: "Some authors New concepts of the pathogenesis of asthma, 2004",
	})
	if m == nil {
		t.Fatal("match = nil, want a match via year extracted from text")
	}
	if m.CitedDOI != "10.1/a" {
		t.Errorf("cited = %q, want 10.1/a", m.CitedDOI)
	}
}

func TestMatchReferenceHighScoreAlone(t *testing.T) {
	ix := testIndex()
	// No author, no year: only an exact-ish title can carry the match.
	m := ix.MatchReference(Reference{Text: "A statistical analysis of citation networks"})
	if m == nil {
		t.Fatal("match = nil, want a high-score-only match")
	}
	if m.CitedDOI != "10.1/b" {
		t.Errorf("cited = %q, want 10.1/b", m.CitedDOI)
	}
}

func TestMatchReferenceNoSignal(t *testing.T) {
	ix := testIndex()
	if m := ix.MatchReference(Reference{Text: ""}); m != nil {
		t.Errorf("match = %+v, want nil for empty text", m)
	}
	if m := ix.MatchReference(Reference{Text: "zzz qqq xxx"}); m != nil {
		t.Errorf("match = %+v, want nil with no shared tokens", m)
	}
}

func TestMatchReferenceFragmentRejected(t *testing.T) {
	ix := testIndex()
	// A one-word fragment is too short to match on, even when a corpus
	// title contains the word.
	if m := ix.MatchReference(Reference{Text: "asthma"}); m != nil {
		t.Errorf("match = %+v, want nil for a one-word fragment", m)
	}
}

func TestYearIn(t *testing.T) {
	cases := []struct {
		s    string
		want int
	}{
		{"Jen CK (1958) Phys Rev 112:1169", 1958},
		{"no year here", 0},
		{"20041 is not a year", 0},
		{"199x", 0},
		{"a 2001 b 2002", 2001},
	}
	for _, c := range cases {
		if got := YearIn(c.s); got != c.want {
			t.Errorf("YearIn(%q) = %d, want %d", c.s, got, c.want)
		}
	}
}

func TestIndexSkipsShortTitlesForFuzzy(t *testing.T) {
	ix := testIndex()
	// "Short" is indexed for DOI edges but never a fuzzy candidate.
	if _, ok := ix.byDOI["10.1/c"]; !ok {
		t.Error("short-title paper missing from byDOI")
	}
	for _, list := range ix.byToken {
		for _, idx := range list {
			if ix.papers[idx].DOI == "10.1/c" {
				t.Error("short-title paper appears in the token index")
			}
		}
	}
}
