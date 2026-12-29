package ingest

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nexus/nauvis/internal/store"
)

func log() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, conn, err := store.Open(context.Background(), t.TempDir()+"/test.db")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return st
}

func writeGz(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestRun_Basic(t *testing.T) {
	inDir := t.TempDir()
	writeGz(t, inDir, "0.json.gz", []byte(`{"items":[{"DOI":"10.1/a"},{"DOI":"10.1/b"}]}`))
	writeGz(t, inDir, "1.json.gz", []byte(`{"items":[{"DOI":"10.1/c"}]}`))
	outDir := t.TempDir()

	ok, failed, err := Run(context.Background(), inDir, outDir, openStore(t), 2, log(), Config{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ok != 2 {
		t.Fatalf("ok = %d, want 2", ok)
	}
	if failed != 0 {
		t.Fatalf("failed = %d, want 0", failed)
	}
	if _, err := os.Stat(filepath.Join(outDir, "0.json")); err != nil {
		t.Fatalf("output 0.json missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "1.json")); err != nil {
		t.Fatalf("output 1.json missing: %v", err)
	}
}

func TestRun_DuplicateDOIs(t *testing.T) {
	inDir := t.TempDir()
	writeGz(t, inDir, "0.json.gz", []byte(`{"items":[{"DOI":"10.1/dup"}]}`))
	writeGz(t, inDir, "1.json.gz", []byte(`{"items":[{"DOI":"10.1/dup"}]}`))
	outDir := t.TempDir()

	ok, failed, err := Run(context.Background(), inDir, outDir, openStore(t), 1, log(), Config{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if ok != 2 {
		t.Fatalf("ok = %d, want 2", ok)
	}
	if failed != 0 {
		t.Fatalf("failed = %d, want 0", failed)
	}
}

func TestRun_DoesNotRecordSameDoITwice(t *testing.T) {
	inDir := t.TempDir()
	writeGz(t, inDir, "0.json.gz", []byte(`{"items":[{"DOI":"10.1/dup"}]}`))
	writeGz(t, inDir, "1.json.gz", []byte(`{"items":[{"DOI":"10.1/dup"}]}`))
	outDir := t.TempDir()

	st := openStore(t)
	Run(context.Background(), inDir, outDir, st, 1, log(), Config{})
	item, err := st.GetByDOI(context.Background(), "10.1/dup")
	if err != nil {
		t.Fatalf("GetByDOI: %v", err)
	}
	if item.Doi != "10.1/dup" {
		t.Fatalf("Doi = %q", item.Doi)
	}
}

func TestRun_InvalidJSONFails(t *testing.T) {
	inDir := t.TempDir()
	writeGz(t, inDir, "0.json.gz", []byte("not json"))
	writeGz(t, inDir, "1.json.gz", []byte(`{"items":[{"DOI":"10.1/a"}]}`))
	outDir := t.TempDir()

	ok, failed, err := Run(context.Background(), inDir, outDir, openStore(t), 1, log(), Config{})
	if ok != 1 {
		t.Fatalf("ok = %d, want 1", ok)
	}
	if failed != 1 {
		t.Fatalf("failed = %d, want 1", failed)
	}
	if err == nil {
		t.Fatalf("expected aggregate error")
	}
	if !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("error = %v", err)
	}
}

func TestRun_StoresFullPathNotBareName(t *testing.T) {
	inDir := t.TempDir()
	writeGz(t, inDir, "0.json.gz", []byte(`{"items":[{"DOI":"10.1/full-path"}]}`))
	outDir := t.TempDir()

	st := openStore(t)
	if _, _, err := Run(context.Background(), inDir, outDir, st, 1, log(), Config{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	item, err := st.GetByDOI(context.Background(), "10.1/full-path")
	if err != nil {
		t.Fatalf("GetByDOI: %v", err)
	}
	if item.File != outDir+"/0.json" {
		t.Fatalf("stored file = %q, want full path %q", item.File, filepath.Join(outDir, "0.json"))
	}
}

func TestRun_Empty(t *testing.T) {
	inDir := t.TempDir()
	ok, failed, err := Run(context.Background(), inDir, t.TempDir(), openStore(t), 0, log(), Config{})
	if ok != 0 || failed != 0 || err != nil {
		t.Fatalf("Run = (%d,%d,%v), want (0,0,nil)", ok, failed, err)
	}
}

func TestRun_IntraFileDuplicateMintsOnce(t *testing.T) {
	var minted []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			CroValue string `json:"cro_value"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		minted = append(minted, req.CroValue)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]string{"croid": "cro-" + strings.ReplaceAll(req.CroValue, "/", "-")})
	}))
	defer srv.Close()

	inDir := t.TempDir()
	writeGz(t, inDir, "0.json.gz", []byte(`{"items":[{"DOI":"10.1/x"},{"DOI":"10.1/x"},{"DOI":"10.1/y"}]}`))
	outDir := t.TempDir()
	pqDir := t.TempDir()

	st := openStore(t)
	if _, failed, err := Run(context.Background(), inDir, outDir, st, 1, log(),
		Config{CROIDURL: srv.URL, ParquetDir: pqDir}); err != nil || failed != 0 {
		t.Fatalf("Run = (%v), want no error and no failures", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(minted) != 2 {
		t.Fatalf("minted = %v, want exactly 10.1/x and 10.1/y once each", minted)
	}
	item, err := st.GetByDOI(context.Background(), "10.1/x")
	if err != nil {
		t.Fatalf("GetByDOI: %v", err)
	}
	if item.Croid != "cro-10.1-x" {
		t.Fatalf("10.1/x croid = %q, want cro-10.1-x (the inserted occurrence must be minted)", item.Croid)
	}
	entries, err := os.ReadDir(pqDir)
	if err != nil {
		t.Fatalf("read parquet dir: %v", err)
	}
	if len(entries) != 2 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("parquet files = %v, want 2", names)
	}
}
