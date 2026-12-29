package parquet

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/parquet-go/parquet-go"
)

func TestConvert_Basic(t *testing.T) {
	json := []byte(`{
		"DOI": "10.1/test",
		"type": "journal-article",
		"publisher": "Test Publisher",
		"title": ["Test Title"],
		"ISSN": ["1234-5678"],
		"reference-count": 5,
		"is-referenced-by-count": 10,
		"author": [
			{"given": "John", "family": "Doe", "affiliation": [{"name": "University"}]}
		],
		"funder": [
			{"name": "Funding Agency", "DOI": "10.13039/1234"}
		],
		"created": {"date-time": "2024-01-01T00:00:00Z"},
		"issued": {"date-time": "2024-06-01T00:00:00Z"},
		"container-title": ["Test Journal"],
		"language": "en",
		"volume": "10",
		"issue": "2",
		"page": "100-200",
		"doi-asserted-by": "publisher",
		"subject": ["Physics", "Chemistry"]
	}`)

	data, err := Convert(json)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Convert returned empty data")
	}

	// Read back the parquet file to verify it is valid
	buf := bytes.NewReader(data)
	r, err := parquet.OpenFile(buf, int64(len(data)))
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}

	if r.NumRows() != 1 {
		t.Errorf("NumRows() = %d, want 1", r.NumRows())
	}

	// Check some column paths exist
	columns := r.Schema().Columns()
	if len(columns) == 0 {
		t.Fatal("expected columns in schema")
	}

	// Verify key column paths
	found := make(map[string]bool)
	for _, col := range columns {
		if len(col) > 0 {
			found[col[len(col)-1]] = true
		}
	}
	for _, key := range []string{"doi", "title", "type", "publisher", "reference_count", "is_referenced_by_count"} {
		if !found[key] {
			t.Errorf("expected column %q not found", key)
		}
	}
}

func TestConvert_Empty(t *testing.T) {
	json := []byte(`{}`)

	data, err := Convert(json)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Convert returned empty data")
	}
}

func TestConvert_InvalidJSON(t *testing.T) {
	json := []byte(`not json`)

	_, err := Convert(json)
	if err == nil {
		t.Fatal("Convert should have returned an error for invalid JSON")
	}
}

func TestConvert_AuthorWithoutName(t *testing.T) {
	json := []byte(`{
		"DOI": "10.1/test2",
		"author": [
			{"given": "Jane", "family": "Smith"}
		]
	}`)

	data, err := Convert(json)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Convert returned empty data")
	}
}

func TestConvert_DateFallback(t *testing.T) {
	json := []byte(`{
		"DOI": "10.1/test3",
		"created": "2024-01-01"
	}`)

	data, err := Convert(json)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Convert returned empty data")
	}
}

func TestNewRecord_TitleArrayAndString(t *testing.T) {
	raw := map[string]json.RawMessage{}
	json.Unmarshal([]byte(`{"title": ["Array Title"]}`), &raw)
	if r := NewRecord(raw); r.Title == nil || *r.Title != "Array Title" {
		t.Fatalf("array title = %v, want \"Array Title\"", r.Title)
	}
	raw = map[string]json.RawMessage{}
	json.Unmarshal([]byte(`{"title": "String Title"}`), &raw)
	if r := NewRecord(raw); r.Title == nil || *r.Title != "String Title" {
		t.Fatalf("string title = %v, want \"String Title\"", r.Title)
	}
	raw = map[string]json.RawMessage{}
	json.Unmarshal([]byte(`{}`), &raw)
	if r := NewRecord(raw); r.Title != nil {
		t.Fatalf("missing title = %v, want nil", *r.Title)
	}
}

func TestNewRecord_DateParts(t *testing.T) {
	raw := map[string]json.RawMessage{}
	json.Unmarshal([]byte(`{
		"issued": {"date-parts": [[2002, 6, 28]]},
		"published-print": {"date-parts": [[2002, 7]]},
		"published-online": {"date-parts": [[2002]]},
		"created": {"date-parts": [[2002, 7, 28]], "date-time": "2002-07-28T21:28:34Z"}
	}`), &raw)
	r := NewRecord(raw)
	for _, tc := range []struct {
		got  *string
		want string
	}{
		{r.Published, "2002-06-28"},
		{r.PublishedPrint, "2002-07"},
		{r.PublishedOnline, "2002"},
		{r.Created, "2002-07-28T21:28:34Z"}, // date-time wins over date-parts
	} {
		if tc.got == nil || *tc.got != tc.want {
			t.Errorf("date = %v, want %q", tc.got, tc.want)
		}
	}
}

func TestNewRecord_ZeroCountsNotNULL(t *testing.T) {
	raw := map[string]json.RawMessage{}
	json.Unmarshal([]byte(`{"is-referenced-by-count": 0, "reference-count": 0}`), &raw)
	r := NewRecord(raw)
	if r.IsReferencedBy == nil || *r.IsReferencedBy != 0 {
		t.Errorf("is_referenced_by_count = %v, want pointer to 0", r.IsReferencedBy)
	}
	if r.ReferenceCount == nil || *r.ReferenceCount != 0 {
		t.Errorf("reference_count = %v, want pointer to 0", r.ReferenceCount)
	}
	raw = map[string]json.RawMessage{}
	json.Unmarshal([]byte(`{}`), &raw)
	r = NewRecord(raw)
	if r.IsReferencedBy != nil || r.ReferenceCount != nil {
		t.Errorf("missing counts = %v/%v, want nil/nil", r.IsReferencedBy, r.ReferenceCount)
	}
}

func TestNewRecord_LargeCountsNotTruncated(t *testing.T) {
	raw := map[string]json.RawMessage{}
	// 3e9 exceeds the int32 range; the column must keep the full value.
	json.Unmarshal([]byte(`{"reference-count": 3000000000, "is-referenced-by-count": 2500000000}`), &raw)
	r := NewRecord(raw)
	if r.ReferenceCount == nil || *r.ReferenceCount != 3000000000 {
		t.Errorf("reference_count = %v, want 3000000000", r.ReferenceCount)
	}
	if r.IsReferencedBy == nil || *r.IsReferencedBy != 2500000000 {
		t.Errorf("is_referenced_by_count = %v, want 2500000000", r.IsReferencedBy)
	}
}

func TestNewRecord_AuthorNameFallback(t *testing.T) {
	raw := map[string]json.RawMessage{}
	json.Unmarshal([]byte(`{"author": [
		{"given": "Jane", "family": "Smith"},
		{"name": "Consortium Group"},
		{"given": "John", "family": "Doe", "affiliation": [{"name": "Uni A"}, {"name": "Uni B"}]}
	]}`), &raw)
	r := NewRecord(raw)
	wantNames := []string{"Jane Smith", "Consortium Group", "John Doe"}
	if len(r.AuthorName) != len(wantNames) {
		t.Fatalf("AuthorName = %v, want %v", r.AuthorName, wantNames)
	}
	for i := range wantNames {
		if r.AuthorName[i] != wantNames[i] {
			t.Errorf("AuthorName[%d] = %q, want %q", i, r.AuthorName[i], wantNames[i])
		}
	}
	if len(r.AuthorAffiliation) != 1 || r.AuthorAffiliation[0] != "Uni A, Uni B" {
		t.Errorf("AuthorAffiliation = %v, want [\"Uni A, Uni B\"]", r.AuthorAffiliation)
	}
}

func TestNewRecord_MissingStringsAreNULL(t *testing.T) {
	raw := map[string]json.RawMessage{}
	json.Unmarshal([]byte(`{"DOI": "10.1/x"}`), &raw)
	r := NewRecord(raw)
	if r.Publisher != nil || r.Abstract != nil || r.Language != nil {
		t.Errorf("missing strings = %v/%v/%v, want nil", r.Publisher, r.Abstract, r.Language)
	}
}
