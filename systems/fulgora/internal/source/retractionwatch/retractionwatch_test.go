package retractionwatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
)

const commitsJSON = `[
  {"id": "aab", "committed_date": "2026-08-15T09:30:00Z"},
  {"id": "bbb", "committed_date": "2026-07-01T00:00:00Z"}
]`

func newGitlabServer(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects/crossref%2Fretraction-watch-data/repository/commits",
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if _, err := w.Write([]byte(commitsJSON)); err != nil {
				t.Errorf("write: %v", err)
			}
		})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestCheckLatest(t *testing.T) {
	s := NewWithAPIBase(newGitlabServer(t))
	got, err := s.CheckLatest(context.Background())
	if err != nil {
		t.Fatalf("CheckLatest: %v", err)
	}
	if got.Version != "2026-08-15" {
		t.Errorf("version = %q, want %q", got.Version, "2026-08-15")
	}
	if got.Filename != "retraction_watch.csv" {
		t.Errorf("filename = %q", got.Filename)
	}
	if got.URL != csvRawURL {
		t.Errorf("url = %q, want %q", got.URL, csvRawURL)
	}
}

func TestCheckLatestErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadRequest)
	}))
	defer srv.Close()
	s := NewWithAPIBase(srv.URL)
	if _, err := s.CheckLatest(context.Background()); err == nil {
		t.Fatal("expected an error on 400")
	}
}

func TestProcessConvertsCSV(t *testing.T) {
	dir := t.TempDir()
	raw := filepath.Join(dir, "input", "retraction_watch.csv")
	if err := os.MkdirAll(filepath.Dir(raw), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(raw, []byte("id,title\ndoi1,Title A\n,Title B;\n"), 0o644); err != nil {
		t.Fatalf("write raw: %v", err)
	}

	s := New()
	outRoot := filepath.Join(dir, "output")
	out, err := s.Process(context.Background(), "2026-08-15", raw, outRoot)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	want := filepath.Join(outRoot, "retractionwatch-2026-08-15.json")
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
	// Only a JSON file should be produced; no legacy CSV in the output dir.
	entries, err := os.ReadDir(outRoot)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	csvs, files := 0, 0
	for _, e := range entries {
		files++
		if strings.HasSuffix(e.Name(), ".csv") {
			csvs++
		}
	}
	if files != 1 || csvs != 0 {
		t.Fatalf("want exactly one .json and no .csv in output, got csv=%d files=%d", csvs, files)
	}

	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	var gotRecords []map[string]string
	dec := json.NewDecoder(bytes.NewReader(b))
	for dec.More() {
		var rec map[string]string
		if err := dec.Decode(&rec); err != nil {
			t.Fatalf("output is not valid NDJSON: %v", err)
		}
		gotRecords = append(gotRecords, rec)
	}
	if len(gotRecords) != 2 {
		t.Fatalf("expected 2 records, got %d", len(gotRecords))
	}
	if gotRecords[0]["id"] != "doi1" || gotRecords[0]["title"] != "Title A" {
		t.Errorf("unexpected first record: %v", gotRecords[0])
	}
	if gotRecords[1]["title"] != "Title B;" {
		t.Errorf("unexpected second record: %v", gotRecords[1])
	}
}

func TestProcessDropsEmptyHeaderColumn(t *testing.T) {
	dir := t.TempDir()
	raw := filepath.Join(dir, "input", "retraction_watch.csv")
	if err := os.MkdirAll(filepath.Dir(raw), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// Trailing comma leaves an empty final column name, which must not appear
	// as an "" key in the NDJSON output.
	if err := os.WriteFile(raw, []byte("id,title,\ndoi1,Title A\n,Title B;\n"), 0o644); err != nil {
		t.Fatalf("write raw: %v", err)
	}

	s := New()
	out, err := s.Process(context.Background(), "2026-08-15", raw, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatalf("Process: %v", err)
	}

	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	var gotRecords []map[string]string
	dec := json.NewDecoder(bytes.NewReader(b))
	for dec.More() {
		var rec map[string]string
		if err := dec.Decode(&rec); err != nil {
			t.Fatalf("output is not valid NDJSON: %v", err)
		}
		gotRecords = append(gotRecords, rec)
	}
	for _, rec := range gotRecords {
		if _, bad := rec[""]; bad || len(rec) != 2 {
			t.Fatalf("empty header column leaked into output: %v", rec)
		}
	}
}

func TestCommitDateParsing(t *testing.T) {
	cases := map[string]string{
		"2026-08-15T09:30:00Z":      "2026-08-15",
		"2026-08-15T09:30:00.123Z":  "2026-08-15",
		"2026-08-15T09:30:00+02:00": "2026-08-15",
	}
	for in, want := range cases {
		got, err := commitDate(in)
		if err != nil {
			t.Fatalf("commitDate(%q): %v", in, err)
		}
		if got != want {
			t.Errorf("commitDate(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCommitDateUnrecognized(t *testing.T) {
	if _, err := commitDate("not-a-date"); err == nil {
		t.Fatal("expected an error for unrecognized date")
	}
}

func TestProcessRejectsBadVersion(t *testing.T) {
	if _, err := New().Process(context.Background(), "", "/does/not/matter", t.TempDir()); err == nil {
		t.Fatal("expected an error for empty version")
	}
}

func TestConvertParquetRetractionWatchJSONArray(t *testing.T) {
	s := New()
	// Current retraction_watch.csv column names: Title, Reason, RetractionNature.
	jsonArr := `[{"ArticleType":"Research Article;","Author":"Doe, J","Country":"US","Institution":"Uni","Journal":"J1","Notes":"test","OriginalPaperDOI":"10.1/orig","OriginalPaperDate":"2020-01-01","Title":"A Study","RetractionDate":"2021-01-01","RetractionDOI":"10.1/retr","Reason":"Error in Analyses","RetractionNature":"Retraction"}]`

	pb, err := s.ConvertParquet([]byte(jsonArr))
	if err != nil {
		t.Fatalf("ConvertParquet: %v", err)
	}
	rows := readParquetRows(t, pb)
	assertRecordMapped(t, rows)
}

func TestConvertParquetRetractionWatchNDJSON(t *testing.T) {
	s := New()
	ndjson := `{"ArticleType":"Research Article;","Author":"Doe, J","Country":"US","Institution":"Uni","Journal":"J1","Notes":"test","OriginalPaperDOI":"10.1/orig","OriginalPaperDate":"2020-01-01","Title":"A Study","RetractionDate":"2021-01-01","RetractionDOI":"10.1/retr","Reason":"Error in Analyses","RetractionNature":"Retraction"}` + "\n"

	pb, err := s.ConvertParquet([]byte(ndjson))
	if err != nil {
		t.Fatalf("ConvertParquet: %v", err)
	}
	rows := readParquetRows(t, pb)
	assertRecordMapped(t, rows)
}

func TestConvertParquetRetractionWatchEmpty(t *testing.T) {
	s := New()
	pb, err := s.ConvertParquet([]byte(""))
	if err != nil {
		t.Fatalf("ConvertParquet: %v", err)
	}
	if pb != nil {
		t.Fatal("expected nil for empty input")
	}
}

func TestEntityIDs(t *testing.T) {
	s := New()
	// The output is NDJSON keyed by CSV column names. Two records share one
	// notice DOI (one notice retracted two papers), one record has no
	// RetractionDOI, and one line does not parse.
	ndjson := `{"OriginalPaperDOI":"10.1/a","RetractionDOI":"10.9/notice"}` + "\n" +
		`{"OriginalPaperDOI":"10.1/b","RetractionDOI":"10.9/notice"}` + "\n" +
		`{"OriginalPaperDOI":"10.1/c","RetractionDOI":""}` + "\n" +
		`not json` + "\n"
	ids, err := s.EntityIDs([]byte(ndjson))
	if err != nil {
		t.Fatalf("EntityIDs: %v", err)
	}
	if len(ids) != 1 || ids[0] != "10.9/notice" {
		t.Fatalf("ids = %v, want [10.9/notice]", ids)
	}
}

// assertRecordMapped checks that the CSV-named keys landed on the right
// Parquet fields.
func assertRecordMapped(t *testing.T, rows []RetractionWatchRecord) {
	t.Helper()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	r := rows[0]
	if r.PaperTitle != "A Study" {
		t.Errorf("paper_title = %q, want the Title column", r.PaperTitle)
	}
	if r.RetractionReason != "Error in Analyses" {
		t.Errorf("retraction_reason = %q, want the Reason column", r.RetractionReason)
	}
	if r.RetractionType != "Retraction" {
		t.Errorf("retraction_type = %q, want the RetractionNature column", r.RetractionType)
	}
	if r.OriginalPaperDOI != "10.1/orig" || r.RetractionDOI != "10.1/retr" {
		t.Errorf("dois = %q / %q", r.OriginalPaperDOI, r.RetractionDOI)
	}
	if r.ArticleType != "Research Article;" || r.Author != "Doe, J" || r.Country != "US" {
		t.Errorf("row = %+v", r)
	}
	if r.Institution != "Uni" || r.Journal != "J1" || r.Notes != "test" {
		t.Errorf("row = %+v", r)
	}
	if r.OriginalPaperDate != "2020-01-01" || r.RetractionDate != "2021-01-01" {
		t.Errorf("row = %+v", r)
	}
}

// readParquetRows decodes Parquet bytes back into rows.
func readParquetRows(t *testing.T, pb []byte) []RetractionWatchRecord {
	t.Helper()
	r := parquet.NewReader(bytes.NewReader(pb))
	var rows []RetractionWatchRecord
	for {
		var row RetractionWatchRecord
		err := r.Read(&row)
		if errors.Is(err, io.EOF) {
			return rows
		}
		if err != nil {
			t.Fatalf("read parquet: %v", err)
		}
		rows = append(rows, row)
	}
}
