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
