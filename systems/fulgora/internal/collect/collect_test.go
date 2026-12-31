package collect

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/nexus/croid/client"
	"github.com/nexus/fulgora/internal/db"
	"github.com/nexus/fulgora/internal/migrate"
	"github.com/nexus/fulgora/internal/source"
	"github.com/nexus/fulgora/internal/store"
)

// fakeSource is a controllable source for testing the collect flow.
type fakeSource struct {
	name    string
	latest  *source.Latest
	lastVer string
	lastOut string
}

func (f *fakeSource) Name() string                                            { return f.name }
func (f *fakeSource) CheckLatest(ctx context.Context) (*source.Latest, error) { return f.latest, nil }
func (f *fakeSource) Process(ctx context.Context, version, rawPath, outRoot string) (string, error) {
	f.lastVer = version
	if err := os.MkdirAll(outRoot, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(outRoot, f.name+"-"+version+".json")
	if err := os.WriteFile(out, []byte("processed"), 0o644); err != nil {
		return "", err
	}
	f.lastOut = out
	return out, nil
}
func (f *fakeSource) ConvertParquet(data []byte) ([]byte, error) {
	return data, nil
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	conn, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "c.db")+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	conn.SetMaxOpenConns(1)
	if err := migrate.Apply(context.Background(), conn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store.New(conn, db.New(conn))
}

func TestCollectEndToEnd(t *testing.T) {
	// Fake download server returns some bytes for the file URL.
	var gotFile string
	dl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotFile = r.URL.Path
		w.Header().Set("Content-Type", "application/zip")
		if _, err := w.Write([]byte("filebytes")); err != nil {
			t.Errorf("write: %v", err)
		}
	}))
	defer dl.Close()

	src := &fakeSource{
		name: "test-src",
		latest: &source.Latest{
			Version:  "9.9",
			URL:      dl.URL + "/v9.9.zip",
			Filename: "v9.9.zip",
		},
	}

	root := t.TempDir()
	s := openStore(t)

	res, err := Collect(context.Background(), src, s, root, "", nil)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if res.Skipped {
		t.Fatal("first collect should not be skipped")
	}
	if res.Version != "9.9" {
		t.Errorf("version = %q", res.Version)
	}
	// The raw file must exist under the README's initial_input layout.
	if !strings.Contains(res.InitialInput, "test-src/initial_input/") {
		t.Errorf("initial_input layout = %q", res.InitialInput)
	}
	if _, err := os.Stat(res.InitialInput); err != nil {
		t.Errorf("initial input file missing: %v", err)
	}
	// The output must have been produced by Process.
	if !filepath.IsAbs(res.Output) && res.Output == "" {
		t.Error("output empty")
	}
	if gotFile != "/v9.9.zip" {
		t.Errorf("download path = %q", gotFile)
	}

	// The store should reflect the new latest for the source.
	latest, err := s.Latest(context.Background(), "test-src")
	if err != nil {
		t.Fatalf("Latest: %v", err)
	}
	if latest.Version != "9.9" {
		t.Errorf("latest version = %q", latest.Version)
	}
}

func TestCollectSkipsAlreadyRecorded(t *testing.T) {
	src := &fakeSource{
		name:   "dedupe",
		latest: &source.Latest{Version: "2.0", URL: "https://example/x", Filename: "x.zip"},
	}
	root := t.TempDir()
	s := openStore(t)
	ctx := context.Background()

	// Seed the version as already recorded.
	if _, err := s.Record(ctx, store.Dataset{Source: "dedupe", Version: "2.0"}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	res, err := Collect(ctx, src, s, root, "", nil)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !res.Skipped {
		t.Fatal("second collect for same version should be skipped")
	}
}

func TestCollectDownloadFailureLeavesNoFile(t *testing.T) {
	src := &fakeSource{
		name:   "faildl",
		latest: &source.Latest{Version: "1.0", URL: "http://127.0.0.1:1/nope", Filename: "n.zip"},
	}
	root := t.TempDir()
	s := openStore(t)

	if _, err := Collect(context.Background(), src, s, root, "", nil); err == nil {
		t.Fatal("expected download to fail")
	}
	// Ensure nothing was recorded for this source.
	if _, err := s.Latest(context.Background(), "faildl"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows, got %v", err)
	}
}

// fakeEntitySource is a fakeSource whose records carry entity ids; its
// Process writes one NDJSON record per id.
type fakeEntitySource struct {
	name    string
	latest  *source.Latest
	ids     []string
	lastOut string
}

func (f *fakeEntitySource) Name() string { return f.name }
func (f *fakeEntitySource) CheckLatest(ctx context.Context) (*source.Latest, error) {
	return f.latest, nil
}
func (f *fakeEntitySource) Process(ctx context.Context, version, rawPath, outRoot string) (string, error) {
	if err := os.MkdirAll(outRoot, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(outRoot, f.name+"-"+version+".json")
	var buf bytes.Buffer
	for _, id := range f.ids {
		line, err := json.Marshal(map[string]string{"id": id})
		if err != nil {
			return "", err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	f.lastOut = out
	return out, nil
}
func (f *fakeEntitySource) ConvertParquet(data []byte) ([]byte, error) { return data, nil }
func (f *fakeEntitySource) EntityIDs(data []byte) ([]string, error) {
	var ids []string
	seen := make(map[string]bool)
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var obj struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(line, &obj); err != nil || obj.ID == "" || seen[obj.ID] {
			continue
		}
		seen[obj.ID] = true
		ids = append(ids, obj.ID)
	}
	return ids, nil
}

// croidStub returns a CROID service stub and a mint counter. Each mint gets a
// distinct CROID of the form STUB-<n>-<crotype>.
func croidStub(t *testing.T) (*client.Client, func() int) {
	t.Helper()
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req client.MintRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode mint request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		n++
		c := fmt.Sprintf("STUB-%04d-%s", n, req.CroType)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(client.MintResponse{
			Croid: c, CroType: req.CroType, CroValue: req.CroValue, System: req.System,
		})
	}))
	t.Cleanup(srv.Close)
	return client.New(srv.URL, "fulgora-test"), func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

func TestCollectMintsEntityCroids(t *testing.T) {
	dl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("filebytes"))
	}))
	defer dl.Close()

	cloidCli, mints := croidStub(t)
	src := &fakeEntitySource{
		name:   "ents",
		latest: &source.Latest{Version: "1.0", URL: dl.URL + "/v1.0.zip", Filename: "v1.0.zip"},
		ids:    []string{"https://ror.org/0000a1abc", "https://ror.org/0000b2def", "https://ror.org/0000a1abc"},
	}
	root := t.TempDir()
	s := openStore(t)

	res, err := Collect(context.Background(), src, s, root, "", cloidCli)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if res.Skipped {
		t.Fatal("first collect should not be skipped")
	}
	// One dataset CROID plus two entity CROIDs; the duplicate id is not minted twice.
	if got := mints(); got != 3 {
		t.Errorf("mint calls = %d, want 3", got)
	}
	have, err := s.EntityCroids(context.Background(), "ents")
	if err != nil {
		t.Fatalf("EntityCroids: %v", err)
	}
	if len(have) != 2 {
		t.Fatalf("entities = %v, want 2", have)
	}
	for _, id := range []string{"https://ror.org/0000a1abc", "https://ror.org/0000b2def"} {
		if have[id] == "" {
			t.Errorf("no croid for %s", id)
		}
	}
}

func TestCollectBackfillsEntityCroidsOnSkip(t *testing.T) {
	src := &fakeEntitySource{
		name:   "back",
		latest: &source.Latest{Version: "1.0", URL: "https://example/x.zip", Filename: "x.zip"},
		ids:    []string{"https://ror.org/0000a1abc"},
	}
	root := t.TempDir()
	s := openStore(t)
	ctx := context.Background()

	// The output file exists on disk from a previous collect; the version is recorded.
	out := filepath.Join(root, "back", "output", "back-1.0.json")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte(`{"id":"https://ror.org/0000a1abc"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Record(ctx, store.Dataset{Source: "back", Version: "1.0", Output: out}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cloidCli, mints := croidStub(t)
	res, err := Collect(ctx, src, s, root, "", cloidCli)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if !res.Skipped {
		t.Fatal("should be skipped")
	}
	have, err := s.EntityCroids(ctx, "back")
	if err != nil {
		t.Fatalf("EntityCroids: %v", err)
	}
	if len(have) != 1 || have["https://ror.org/0000a1abc"] == "" {
		t.Fatalf("entities = %v, want the seeded id", have)
	}
	first := mints()

	// A second fetch mints nothing new.
	if _, err := Collect(ctx, src, s, root, "", cloidCli); err != nil {
		t.Fatalf("Collect again: %v", err)
	}
	if got := mints(); got != first {
		t.Errorf("second fetch minted %d more croids, want 0", got-first)
	}
}

func TestCollectWritesParquetBesideOutput(t *testing.T) {
	dl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("filebytes"))
	}))
	defer dl.Close()

	src := &fakeSource{
		name:   "pq",
		latest: &source.Latest{Version: "1.0", URL: dl.URL + "/v1.0.zip", Filename: "v1.0.zip"},
	}
	root := t.TempDir()
	s := openStore(t)

	res, err := Collect(context.Background(), src, s, root, filepath.Join(root, "parquet"), nil)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	// The consolidated parquet lands next to the JSON output, where
	// vulcanus derives its path from the recorded output path.
	want := filepath.Join(filepath.Dir(res.Output), "pq-1.0.parquet")
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("consolidated parquet missing at %s: %v", want, err)
	}

	// With no CROID client, nothing is written into the parquet dir.
	if entries, err := os.ReadDir(filepath.Join(root, "parquet")); err == nil && len(entries) != 0 {
		t.Fatalf("parquet dir should be empty without a CROID client, got %v", entries)
	}
}
