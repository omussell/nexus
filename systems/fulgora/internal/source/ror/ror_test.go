package ror

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/parquet-go/parquet-go"
)

const apiJSON = `{
  "hits": {
    "hits": [
      {
        "id": 8436953,
        "files": [
          {"key": "v1.34-2023-10-12-ror-data.zip",
           "links": {"self": "https://example/api/records/8436953/files/v1.34-2023-10-12-ror-data.zip"}},
          {"key": "v1.34-2023-10-12-ror-data.xml",
           "links": {"self": "https://example/api/records/8436953/files/v1.34-2023-10-12-ror-data.xml"}},
          {"key": "v1.34-2023-10-12-ror-data.csv",
           "links": {"self": "https://example/api/records/8436953/files/v1.34-2023-10-12-ror-data.csv"}}
        ]
      },
      {
        "id": 1,
        "files": [{"key": "v1.00-data.csv", "links": {"self": "https://example/api/records/1/files/v1.00-data.csv"}}]
      }
    ]
  }
}`

func newAPIServer(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/communities/ror-data/records", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(apiJSON)); err != nil {
			t.Errorf("write: %v", err)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestCheckLatest(t *testing.T) {
	s := NewWithAPIBase(newAPIServer(t))
	got, err := s.CheckLatest(context.Background())
	if err != nil {
		t.Fatalf("CheckLatest: %v", err)
	}
	if got.Version != "1.34" {
		t.Errorf("version = %q, want %q", got.Version, "1.34")
	}
	// The zip dump is picked regardless of its position in the file list.
	wantURL := "https://example/api/records/8436953/files/v1.34-2023-10-12-ror-data.zip/content"
	if got.URL != wantURL {
		t.Errorf("url = %q, want %q", got.URL, wantURL)
	}
	if got.Filename != "v1.34-2023-10-12-ror-data.zip" {
		t.Errorf("filename = %q", got.Filename)
	}
}

func TestCheckLatestNoZip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"hits":{"hits":[{"id":1,"files":[{"key":"v1.00-data.csv","links":{"self":"https://example/api/records/1/files/v1.00-data.csv"}}]}]}}`))
	}))
	defer srv.Close()

	s := NewWithAPIBase(srv.URL)
	if _, err := s.CheckLatest(context.Background()); err == nil {
		t.Fatal("expected an error when the record has no .zip file")
	}
}

func TestCheckLatestErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	s := NewWithAPIBase(srv.URL)
	if _, err := s.CheckLatest(context.Background()); err == nil {
		t.Fatal("expected an error on 503")
	}
}

func TestProcessConvertsToOneJSON(t *testing.T) {
	dir := t.TempDir()
	raw := filepath.Join(dir, "v1.34-2023-10-12-ror-data.zip")
	if err := writeZip(raw, map[string]string{
		"v.1.34.json":          `[{"id":"https://ror.org/0001"},{"id":"https://ror.org/0002"}]`,
		"v2.12-2026-08-25.csv": "id,name\nhttps://ror.org/0003,Some Org",
	}); err != nil {
		t.Fatalf("writeZip: %v", err)
	}

	outRoot := filepath.Join(dir, "output")
	s := New()
	out, err := s.Process(context.Background(), "1.34", raw, outRoot)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	want := filepath.Join(outRoot, "ror-1.34.json")
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
	// The CSV entry of the same dump must not be written to the output.
	if _, err := os.Stat(filepath.Join(outRoot, "v2.12-2026-08-25.csv")); !os.IsNotExist(err) {
		t.Fatal("csv entry leaked into the output directory")
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	var got []map[string]any
	dec := json.NewDecoder(bytes.NewReader(b))
	for dec.More() {
		var rec map[string]any
		if err := dec.Decode(&rec); err != nil {
			t.Fatalf("output is not valid NDJSON: %v", err)
		}
		got = append(got, rec)
	}
	if len(got) != 2 || got[1]["id"] != "https://ror.org/0002" {
		t.Fatalf("unexpected output %v", got)
	}
}

func TestProcessRejectsBadVersion(t *testing.T) {
	if _, err := New().Process(context.Background(), "", "/does/not/matter", t.TempDir()); err == nil {
		t.Fatal("expected an error for empty version")
	}
}

// TestVersionFromFilename pins the label extraction for a few real-world names.
func TestVersionFromFilename(t *testing.T) {
	cases := map[string]string{
		"v1.34-2023-10-12-ror-data.zip": "1.34",
		"v1.63-2025-01-01-ror-data.xml": "1.63",
		"1.63":                          "1.63",
	}
	for in, want := range cases {
		if got := versionFromFilename(in); got != want {
			t.Errorf("versionFromFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSafeJoin pins the zip-slip guard.
func TestSafeJoinEscapes(t *testing.T) {
	want := filepath.Join("out", "ok.csv")
	got, err := safeJoin("out", "ok.csv")
	if err != nil || got != want {
		t.Fatalf("safeJoin(ok) = %q, %v", got, err)
	}
	if _, err := safeJoin("out", "../evil.csv"); err == nil {
		t.Fatal("expected escape to be rejected")
	}
}

func TestCheckLatestMalformedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{not json"))
	}))
	defer srv.Close()
	s := NewWithAPIBase(srv.URL)
	if _, err := s.CheckLatest(context.Background()); err == nil {
		t.Fatal("expected error on malformed JSON")
	}
}

func TestConvertParquetROR(t *testing.T) {
	s := New()
	// Real ROR dump record shape: names[] of {value, types, lang}, country
	// under locations[0].geonames_details, links[] of {type, value},
	// external_ids[] of {type, all, preferred}, integer established.
	ndjson := `{"id":"https://ror.org/02d439m40","names":[{"value":"UMHRI","types":["acronym"],"lang":null},{"value":"University Mental Health Research Institute","types":["ror_display","label"],"lang":"en"}],"types":["education"],"status":"active","locations":[{"geonames_details":{"country_code":"GR","country_name":"Greece"}}],"links":[{"type":"website","value":"https://www.epipsi.gr/"}],"external_ids":[{"type":"grid","all":["grid.1088.1"],"preferred":"grid.1088.1"},{"type":"isni","all":["0000 0004 0622 6844"],"preferred":null}],"established":1989}` + "\n" +
		`{"id":"https://ror.org/00000002","names":[{"value":"Beta Institute","types":["label"],"lang":"en"}],"status":"active"}` + "\n" +
		`{"id":"https://ror.org/00000003","names":[{"value":"Gamma Label","types":["label"],"lang":"en"},{"value":"Gamma Display","types":["ror_display","label"],"lang":"it"}],"status":"active"}`

	pb, err := s.ConvertParquet([]byte(ndjson))
	if err != nil {
		t.Fatalf("ConvertParquet: %v", err)
	}
	rows := readParquetRows(t, pb)
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}

	r0 := rows[0]
	if r0.ID != "https://ror.org/02d439m40" {
		t.Errorf("ror_id = %q", r0.ID)
	}
	if r0.Name != "University Mental Health Research Institute" {
		t.Errorf("name = %q, want the ror_display name", r0.Name)
	}
	if r0.Country != "GR" {
		t.Errorf("country = %q, want GR", r0.Country)
	}
	if r0.Status != "active" {
		t.Errorf("status = %q", r0.Status)
	}
	if len(r0.Names) != 2 || r0.Names[0] != "UMHRI" || r0.Names[1] != "University Mental Health Research Institute" {
		t.Errorf("names = %v", r0.Names)
	}
	if r0.Acronym != "UMHRI" {
		t.Errorf("acronym = %q", r0.Acronym)
	}
	if len(r0.Labels) != 1 || r0.Labels[0] != "University Mental Health Research Institute" {
		t.Errorf("labels = %v", r0.Labels)
	}
	if len(r0.Types) != 1 || r0.Types[0] != "education" {
		t.Errorf("types = %v", r0.Types)
	}
	if len(r0.Links) != 1 || r0.Links[0] != "https://www.epipsi.gr/" {
		t.Errorf("links = %v", r0.Links)
	}
	if r0.ExternalIDs["grid"] != "grid.1088.1" || r0.ExternalIDs["isni"] != "0000 0004 0622 6844" {
		t.Errorf("external_ids = %v", r0.ExternalIDs)
	}
	if r0.Established != 1989 {
		t.Errorf("established = %d", r0.Established)
	}

	// The second record has only a label name: it becomes the display name,
	// and the missing fields stay empty.
	r1 := rows[1]
	if r1.Name != "Beta Institute" {
		t.Errorf("name = %q, want the label name", r1.Name)
	}
	if r1.Country != "" || r1.Status != "active" || r1.Established != 0 {
		t.Errorf("row 1 = %+v", r1)
	}

	// The third record lists a plain label before the ror_display entry: the
	// ror_display name still wins.
	r2 := rows[2]
	if r2.Name != "Gamma Display" {
		t.Errorf("name = %q, want the ror_display name despite the earlier label", r2.Name)
	}
	if len(r2.Labels) != 2 {
		t.Errorf("labels = %v, want both label entries", r2.Labels)
	}
}

func TestConvertParquetROREmpty(t *testing.T) {
	s := New()
	pb, err := s.ConvertParquet([]byte(""))
	if err != nil {
		t.Fatalf("ConvertParquet: %v", err)
	}
	if pb != nil {
		t.Fatal("expected nil for empty input")
	}
}

// readParquetRows decodes Parquet bytes back into rows.
func readParquetRows(t *testing.T, pb []byte) []ROROrganization {
	t.Helper()
	r := parquet.NewReader(bytes.NewReader(pb))
	var rows []ROROrganization
	for {
		var row ROROrganization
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

func TestEntityIDs(t *testing.T) {
	s := New()
	data := []byte(`{"id":"https://ror.org/0000a1abc","names":[]}
{"id":"https://ror.org/0000b2def"}
{"id":"https://ror.org/0000a1abc"}
not json at all
{"names":[]}
`)
	ids, err := s.EntityIDs(data)
	if err != nil {
		t.Fatalf("EntityIDs: %v", err)
	}
	want := []string{"https://ror.org/0000a1abc", "https://ror.org/0000b2def"}
	if len(ids) != len(want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Errorf("ids[%d] = %q, want %q", i, ids[i], want[i])
		}
	}
}

// writeZip creates a zip at path with the given name->content entries.
func writeZip(path string, files map[string]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(content)); err != nil {
			return err
		}
	}
	return zw.Close()
}
