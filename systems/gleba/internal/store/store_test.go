package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/nexus/gleba/internal/vulcanus"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "gleba.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return st
}

func TestRunLifecycle(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	if _, err := st.LatestRun(ctx, "citations"); err != sql.ErrNoRows {
		t.Fatalf("latest run of unknown stat = %v, want sql.ErrNoRows", err)
	}

	first, err := st.BeginRun(ctx, "citations", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.FinishRun(ctx, first, 10); err != nil {
		t.Fatalf("finish run: %v", err)
	}
	second, err := st.BeginRun(ctx, "citations", "fp2")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.FinishRun(ctx, second, 20); err != nil {
		t.Fatalf("finish run: %v", err)
	}

	r, err := st.LatestRun(ctx, "citations")
	if err != nil {
		t.Fatalf("latest run: %v", err)
	}
	if r.ID != second {
		t.Errorf("latest run id = %d, want %d", r.ID, second)
	}
	if r.Fingerprint != "fp2" {
		t.Errorf("fingerprint = %q, want fp2", r.Fingerprint)
	}
	if !r.FinishedAt.Valid {
		t.Error("finished_at unset on a finished run")
	}
	if r.Rows != 20 {
		t.Errorf("rows = %d, want 20", r.Rows)
	}
}

func TestStale(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	stale, err := st.Stale(ctx, "citations", "fp1")
	if err != nil {
		t.Fatalf("stale: %v", err)
	}
	if !stale {
		t.Error("stat with no runs should be stale")
	}

	runID, err := st.BeginRun(ctx, "citations", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.FinishRun(ctx, runID, 1); err != nil {
		t.Fatalf("finish run: %v", err)
	}

	stale, err = st.Stale(ctx, "citations", "fp1")
	if err != nil {
		t.Fatalf("stale: %v", err)
	}
	if stale {
		t.Error("stat computed from the current fingerprint should be fresh")
	}

	stale, err = st.Stale(ctx, "citations", "fp2")
	if err != nil {
		t.Fatalf("stale: %v", err)
	}
	if !stale {
		t.Error("stat computed from a different fingerprint should be stale")
	}
}

func TestReplaceCitations(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	run1, err := st.BeginRun(ctx, "citations", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceCitations(ctx, run1, []vulcanus.Citation{
		{Doi: "10.1/a", Croid: "croid-a", CitedBy: 5},
		{Doi: "10.1/b", Croid: "croid-b", CitedBy: 0},
	}); err != nil {
		t.Fatalf("replace citations: %v", err)
	}

	run2, err := st.BeginRun(ctx, "citations", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceCitations(ctx, run2, []vulcanus.Citation{
		{Doi: "10.1/c", Croid: "croid-c", CitedBy: 2},
	}); err != nil {
		t.Fatalf("replace citations: %v", err)
	}

	var count int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM citations`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Errorf("citation rows = %d, want 1 (replace, not accumulate)", count)
	}
	var doi string
	if err := st.db.QueryRow(`SELECT doi FROM citations`).Scan(&doi); err != nil {
		t.Fatalf("query: %v", err)
	}
	if doi != "10.1/c" {
		t.Errorf("doi = %q, want 10.1/c", doi)
	}
}

func TestCitationsByCroid(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	runID, err := st.BeginRun(ctx, "citations", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceCitations(ctx, runID, []vulcanus.Citation{
		{Doi: "10.1/a", Croid: "croid-a", CitedBy: 5},
	}); err != nil {
		t.Fatalf("replace citations: %v", err)
	}

	info, err := st.CitationsByCroid(ctx, "croid-a")
	if err != nil {
		t.Fatalf("citations by croid: %v", err)
	}
	if info.Doi != "10.1/a" || info.CitedBy != 5 {
		t.Errorf("info = %+v, want {10.1/a 5}", info)
	}

	if _, err := st.CitationsByCroid(ctx, "unknown"); err != sql.ErrNoRows {
		t.Errorf("unknown croid = %v, want sql.ErrNoRows", err)
	}
}

func TestMigrateAddsCroidColumn(t *testing.T) {
	// A registry created before the croid column existed.
	path := filepath.Join(t.TempDir(), "gleba.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE citations (doi TEXT PRIMARY KEY, cited_by INTEGER NOT NULL, run INTEGER NOT NULL)`); err != nil {
		t.Fatalf("create old citations: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO citations VALUES ('10.1/a', 5, 1)`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	db.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var croid string
	if err := st.db.QueryRow(`SELECT croid FROM citations WHERE doi = '10.1/a'`).Scan(&croid); err != nil {
		t.Fatalf("query: %v", err)
	}
	if croid != "" {
		t.Errorf("migrated croid = %q, want empty default", croid)
	}
}

func TestReplaceSourceVolume(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	runID, err := st.BeginRun(ctx, "volume", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceSourceVolume(ctx, runID, []vulcanus.SourceVolume{
		{Source: "nauvis", Records: 3},
		{Source: "ror", Records: 1},
	}); err != nil {
		t.Fatalf("replace volume: %v", err)
	}

	var count int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM source_volume`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Errorf("volume rows = %d, want 2", count)
	}
}

func TestReplaceRetractions(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	runID, err := st.BeginRun(ctx, "retractions", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceRetractions(ctx, runID, vulcanus.RetractionStats{Papers: 10, Notices: 11}); err != nil {
		t.Fatalf("replace retractions: %v", err)
	}

	var papers, notices int64
	if err := st.db.QueryRow(`SELECT papers, notices FROM retractions`).Scan(&papers, &notices); err != nil {
		t.Fatalf("query: %v", err)
	}
	if papers != 10 || notices != 11 {
		t.Errorf("retractions = (%d, %d), want (10, 11)", papers, notices)
	}
}

func TestReplaceRORMatches(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	runID, err := st.BeginRun(ctx, "ror-match", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceRORMatches(ctx, runID, []vulcanus.RORMatchStats{
		{Kind: "funder", Matches: 715, Items: 400, AvgConfidence: 0.85},
	}); err != nil {
		t.Fatalf("replace ror matches: %v", err)
	}

	var kind string
	var matches int64
	if err := st.db.QueryRow(`SELECT kind, matches FROM ror_matches`).Scan(&kind, &matches); err != nil {
		t.Fatalf("query: %v", err)
	}
	if kind != "funder" || matches != 715 {
		t.Errorf("ror match = (%q, %d), want (funder, 715)", kind, matches)
	}
}

func TestPeriodOf(t *testing.T) {
	if PeriodOf(2026, 2026) != PeriodCurrent || PeriodOf(2024, 2026) != PeriodCurrent {
		t.Error("years within the current window should be current")
	}
	if PeriodOf(2023, 2026) != PeriodBackfile || PeriodOf(0, 2026) != PeriodBackfile {
		t.Error("older and undated years should be backfile")
	}
}

func TestReplaceParticipation(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	recs := []vulcanus.ParticipationRecord{
		{Member: 140, Type: "journal-article", Year: 2024},
		{Member: 140, Type: "journal-article", Year: 2001},
		{Member: 140, Type: "monograph", Year: 2025},
		{Member: 286, Type: "journal-article", Year: 2026},
	}
	recs[0].Coverage[elementIndexOf(t, "references")] = true
	recs[0].Coverage[elementIndexOf(t, "abstracts")] = true
	recs[1].Coverage[elementIndexOf(t, "references")] = true

	runID, err := st.BeginRun(ctx, "participation", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceParticipation(ctx, runID, recs, 2026); err != nil {
		t.Fatalf("replace participation: %v", err)
	}

	// Types: member 140 has 2 journal-articles and 1 monograph in "all".
	var journalAll, journalCurrent, journalBack, monoAll int64
	if err := st.db.QueryRow(`SELECT records FROM participation_types WHERE member_id=140 AND period='all' AND type='journal-article'`).Scan(&journalAll); err != nil {
		t.Fatalf("query journal all: %v", err)
	}
	if err := st.db.QueryRow(`SELECT records FROM participation_types WHERE member_id=140 AND period='current' AND type='journal-article'`).Scan(&journalCurrent); err != nil {
		t.Fatalf("query journal current: %v", err)
	}
	if err := st.db.QueryRow(`SELECT records FROM participation_types WHERE member_id=140 AND period='backfile' AND type='journal-article'`).Scan(&journalBack); err != nil {
		t.Fatalf("query journal backfile: %v", err)
	}
	if err := st.db.QueryRow(`SELECT records FROM participation_types WHERE member_id=140 AND period='all' AND type='monograph'`).Scan(&monoAll); err != nil {
		t.Fatalf("query monograph: %v", err)
	}
	if journalAll != 2 || journalCurrent != 1 || journalBack != 1 || monoAll != 1 {
		t.Errorf("type counts = (%d, %d, %d, %d), want (2, 1, 1, 1)", journalAll, journalCurrent, journalBack, monoAll)
	}

	// Coverage: references present on both journal articles, abstracts on one.
	var refsPresent, refsTotal, absPresent int64
	if err := st.db.QueryRow(`SELECT present, total FROM participation_coverage WHERE member_id=140 AND period='all' AND type='journal-article' AND element='references'`).Scan(&refsPresent, &refsTotal); err != nil {
		t.Fatalf("query references coverage: %v", err)
	}
	if err := st.db.QueryRow(`SELECT present FROM participation_coverage WHERE member_id=140 AND period='all' AND type='journal-article' AND element='abstracts'`).Scan(&absPresent); err != nil {
		t.Fatalf("query abstracts coverage: %v", err)
	}
	if refsPresent != 2 || refsTotal != 2 || absPresent != 1 {
		t.Errorf("coverage = (refs %d/%d, abstracts %d), want (2/2, 1)", refsPresent, refsTotal, absPresent)
	}

	// Years: 2024, 2025 and 2001 for member 140.
	var years int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM participation_years WHERE member_id=140`).Scan(&years); err != nil {
		t.Fatalf("query years: %v", err)
	}
	if years != 3 {
		t.Errorf("year rows = %d, want 3", years)
	}
}

// elementIndexOf returns the index of one coverage element, failing the test
// when the name is unknown.
func elementIndexOf(t *testing.T, name string) int {
	t.Helper()
	for i, e := range vulcanus.CoverageElements {
		if e == name {
			return i
		}
	}
	t.Fatalf("unknown coverage element %q", name)
	return -1
}

func TestSearchMembers(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	recs := []vulcanus.ParticipationRecord{
		{Member: 140, Type: "journal-article", Year: 2024},
		{Member: 140, Type: "journal-article", Year: 2024},
		{Member: 286, Type: "journal-article", Year: 2024},
	}
	runID, err := st.BeginRun(ctx, "participation", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceParticipation(ctx, runID, recs, 2026); err != nil {
		t.Fatalf("replace participation: %v", err)
	}
	if err := st.ReplaceMembers(ctx, []vulcanus.Member{
		{ID: 140, Name: "Emerald", Location: "London, UK", Prefixes: "10.1108"},
	}); err != nil {
		t.Fatalf("replace members: %v", err)
	}

	hits, err := st.SearchMembers(ctx, "", 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(hits) != 2 || hits[0].ID != 140 || hits[0].Records != 2 || hits[0].Name != "Emerald" {
		t.Errorf("hits = %+v, want 140 (2 records, Emerald) first", hits)
	}

	hits, err = st.SearchMembers(ctx, "emeral", 10)
	if err != nil {
		t.Fatalf("search by name: %v", err)
	}
	if len(hits) != 1 || hits[0].ID != 140 {
		t.Errorf("name search hits = %+v, want only member 140", hits)
	}

	hits, err = st.SearchMembers(ctx, "10.1108", 10)
	if err != nil {
		t.Fatalf("search by prefix: %v", err)
	}
	if len(hits) != 1 || hits[0].ID != 140 {
		t.Errorf("prefix search hits = %+v, want only member 140", hits)
	}

	hits, err = st.SearchMembers(ctx, "286", 10)
	if err != nil {
		t.Fatalf("search by id: %v", err)
	}
	if len(hits) != 1 || hits[0].ID != 286 {
		t.Errorf("id search hits = %+v, want only member 286", hits)
	}
}

// TestSearchMembersWildcards checks that LIKE metacharacters in the query
// match literally instead of acting as wildcards.
func TestSearchMembersWildcards(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	recs := []vulcanus.ParticipationRecord{
		{Member: 1, Type: "journal-article", Year: 2024},
		{Member: 2, Type: "journal-article", Year: 2024},
	}
	runID, err := st.BeginRun(ctx, "participation", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceParticipation(ctx, runID, recs, 2026); err != nil {
		t.Fatalf("replace participation: %v", err)
	}
	if err := st.ReplaceMembers(ctx, []vulcanus.Member{
		{ID: 1, Name: "Plain Press", Location: "", Prefixes: "10.1"},
		{ID: 2, Name: `100%_off`, Location: "", Prefixes: "10.2"},
	}); err != nil {
		t.Fatalf("replace members: %v", err)
	}

	for _, q := range []string{"%", "_", `100%_off`} {
		hits, err := st.SearchMembers(ctx, q, 10)
		if err != nil {
			t.Fatalf("search %q: %v", q, err)
		}
		if len(hits) != 1 || hits[0].ID != 2 {
			t.Errorf("search %q hits = %+v, want only member 2", q, hits)
		}
	}
}

func TestMemberReport(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	recs := []vulcanus.ParticipationRecord{
		{Member: 140, Type: "journal-article", Year: 2024},
		{Member: 140, Type: "journal-article", Year: 2001},
	}
	recs[0].Coverage[elementIndexOf(t, "references")] = true
	runID, err := st.BeginRun(ctx, "participation", "fp1")
	if err != nil {
		t.Fatalf("begin run: %v", err)
	}
	if err := st.ReplaceParticipation(ctx, runID, recs, 2026); err != nil {
		t.Fatalf("replace participation: %v", err)
	}
	if err := st.ReplaceMembers(ctx, []vulcanus.Member{
		{ID: 140, Name: "Emerald", Location: "London, UK", Prefixes: "10.1108,10.1016"},
	}); err != nil {
		t.Fatalf("replace members: %v", err)
	}

	rep, err := st.MemberReport(ctx, 140)
	if err != nil {
		t.Fatalf("member report: %v", err)
	}
	if rep.Name != "Emerald" || rep.Location != "London, UK" {
		t.Errorf("identity = (%q, %q), want (Emerald, London, UK)", rep.Name, rep.Location)
	}
	if len(rep.Prefixes) != 2 || rep.Prefixes[0] != "10.1108" {
		t.Errorf("prefixes = %v, want [10.1108 10.1016]", rep.Prefixes)
	}
	if rep.Counts[PeriodAll] != 2 || rep.Counts[PeriodCurrent] != 1 || rep.Counts[PeriodBackfile] != 1 {
		t.Errorf("counts = %v, want all 2, current 1, backfile 1", rep.Counts)
	}
	if len(rep.Types[PeriodAll]) != 1 || rep.Types[PeriodAll][0].Records != 2 {
		t.Errorf("types all = %+v, want one journal-article with 2 records", rep.Types[PeriodAll])
	}
	if len(rep.Years) != 2 {
		t.Errorf("years = %+v, want 2", rep.Years)
	}
	scores := rep.Coverage[PeriodAll]["journal-article"]
	if len(scores) != len(vulcanus.CoverageElements) {
		t.Fatalf("coverage elements = %d, want %d", len(scores), len(vulcanus.CoverageElements))
	}
	for _, sc := range scores {
		want := int64(0)
		if sc.Element == "references" {
			want = 1
		}
		if sc.Present != want || sc.Total != 2 {
			t.Errorf("coverage %s = (%d/%d), want (%d/2)", sc.Element, sc.Present, sc.Total, want)
		}
	}

	if _, err := st.MemberReport(ctx, 999); err != sql.ErrNoRows {
		t.Errorf("unknown member = %v, want sql.ErrNoRows", err)
	}
}
