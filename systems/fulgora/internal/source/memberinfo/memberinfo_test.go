package memberinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"
)

func TestCheckLatest(t *testing.T) {
	s := NewWithAPIBase("https://api.example")
	latest, err := s.CheckLatest(context.Background())
	if err != nil {
		t.Fatalf("CheckLatest: %v", err)
	}
	if want := time.Now().UTC().Format("2006-01-02"); latest.Version != want {
		t.Errorf("version = %q, want %q", latest.Version, want)
	}
	if latest.URL != "https://api.example/members?rows=1000&cursor=*" {
		t.Errorf("url = %q", latest.URL)
	}
	if latest.Filename != "members.json" {
		t.Errorf("filename = %q", latest.Filename)
	}
}

// pageJSON builds one page of the members API response.
func pageJSON(nextCursor string, items ...string) string {
	var buf bytes.Buffer
	buf.WriteString(`{"status":"ok","message":{"next-cursor":`)
	if nextCursor == "" {
		buf.WriteString(`""`)
	} else {
		fmt.Fprintf(&buf, "%q", nextCursor)
	}
	buf.WriteString(`,"items":[`)
	for i, item := range items {
		if i > 0 {
			buf.WriteString(",")
		}
		buf.WriteString(item)
	}
	buf.WriteString(`]}}`)
	return buf.String()
}

func TestProcessWalksCursor(t *testing.T) {
	pages := map[string]string{
		"*": pageJSON("c2", `{"id":140,"primary-name":"Emerald","location":"London, UK","prefixes":["10.1108"]}`),
		"c2": pageJSON("",
			`{"id":286,"primary-name":"Oxford University Press","names":["Oxford University Press"],"prefixes":["10.1093"]}`,
			`{"id":297,"primary-name":"Nature Publishing Group"}`),
	}

	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		cursor := r.URL.Query().Get("cursor")
		body, ok := pages[cursor]
		if !ok {
			t.Errorf("unexpected cursor %q", cursor)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	raw := filepath.Join(t.TempDir(), "members.json")
	if err := os.WriteFile(raw, []byte(pages["*"]), 0o644); err != nil {
		t.Fatalf("write raw page: %v", err)
	}

	s := NewWithAPIBase(srv.URL)
	outPath, err := s.Process(context.Background(), "2026-12-31", raw, t.TempDir())
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if requests != 1 {
		t.Errorf("requests = %d, want 1 (only the c2 page)", requests)
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if got := filepath.Base(outPath); got != "member_info-2026-12-31.json" {
		t.Errorf("output name = %q", got)
	}

	var members []Member
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte{'\n'}) {
		var m Member
		if err := json.Unmarshal(line, &m); err != nil {
			t.Fatalf("decode output line %q: %v", line, err)
		}
		members = append(members, m)
	}
	if len(members) != 3 {
		t.Fatalf("members = %d, want 3", len(members))
	}
	if members[0].ID != 140 || members[0].PrimaryName != "Emerald" || members[0].Location != "London, UK" {
		t.Errorf("member 0 = %+v", members[0])
	}
	if len(members[1].Names) != 1 || members[1].Names[0] != "Oxford University Press" {
		t.Errorf("member 1 names = %v", members[1].Names)
	}
	if members[2].ID != 297 || members[2].Location != "" {
		t.Errorf("member 2 = %+v", members[2])
	}
}

func TestProcessSinglePage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("no further request expected for a single-page roster")
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	raw := filepath.Join(t.TempDir(), "members.json")
	if err := os.WriteFile(raw, []byte(pageJSON("", `{"id":140,"primary-name":"Emerald"}`)), 0o644); err != nil {
		t.Fatalf("write raw page: %v", err)
	}

	s := NewWithAPIBase(srv.URL)
	outPath, err := s.Process(context.Background(), "2026-12-31", raw, t.TempDir())
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Contains(data, []byte(`"primary-name":"Emerald"`)) {
		t.Errorf("output = %q, want the member recorded", data)
	}
}

func TestProcessFetchError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	raw := filepath.Join(t.TempDir(), "members.json")
	if err := os.WriteFile(raw, []byte(pageJSON("c2", `{"id":140,"primary-name":"Emerald"}`)), 0o644); err != nil {
		t.Fatalf("write raw page: %v", err)
	}

	s := NewWithAPIBase(srv.URL)
	if _, err := s.Process(context.Background(), "2026-12-31", raw, t.TempDir()); err == nil {
		t.Fatal("Process succeeded against a failing API, want error")
	}
}

func TestConvertParquet(t *testing.T) {
	s := New()
	data := []byte(`{"id":140,"primary-name":"Emerald","names":["Emerald"],"location":"London, UK","prefixes":["10.1108","10.1016"]}
{"id":297,"primary-name":"Nature Publishing Group"}
`)

	pb, err := s.ConvertParquet(data)
	if err != nil {
		t.Fatalf("ConvertParquet: %v", err)
	}

	r := parquet.NewReader(bytes.NewReader(pb))
	var rows []memberRow
	for {
		var row memberRow
		err := r.Read(&row)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("read parquet: %v", err)
		}
		rows = append(rows, row)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].ID != 140 || rows[0].PrimaryName != "Emerald" || rows[0].Location != "London, UK" {
		t.Errorf("row 0 = %+v", rows[0])
	}
	if len(rows[0].Prefixes) != 2 || rows[0].Prefixes[1] != "10.1016" {
		t.Errorf("row 0 prefixes = %v", rows[0].Prefixes)
	}
	if rows[1].ID != 297 || rows[1].Location != "" {
		t.Errorf("row 1 = %+v", rows[1])
	}

	empty, err := s.ConvertParquet([]byte(""))
	if err != nil {
		t.Fatalf("ConvertParquet empty: %v", err)
	}
	if empty != nil {
		t.Error("expected nil for empty input")
	}
}

func TestEntityIDs(t *testing.T) {
	s := New()
	data := []byte(`{"id":140,"primary-name":"Emerald"}
{"id":286,"primary-name":"Oxford"}
{"id":140,"primary-name":"Emerald"}
{"primary-name":"No id"}
`)
	ids, err := s.EntityIDs(data)
	if err != nil {
		t.Fatalf("EntityIDs: %v", err)
	}
	if len(ids) != 2 || ids[0] != "140" || ids[1] != "286" {
		t.Errorf("ids = %v, want [140 286]", ids)
	}
}