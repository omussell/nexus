// Package extract reads the Crossref snapshot files: it decompresses a
// gzip-compressed item file, validates that it is a single well-formed JSON
// value, and writes each item in the input's "items" array out on its own line
// as an NDJSON file. This lets downstream systems consume the items row by row
// instead of as a single array.
package extract

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/parquet-go/parquet-go"
	pq "github.com/nexus/nauvis/internal/parquet"

	"github.com/nexus/pid/pid"
)

// Process decompresses inPath, validates the payload as one JSON value, and
// writes each item in its "items" array out on its own line as an NDJSON file.
// It returns the DOIs of the items in input order, the full JSON messages for
// each item that has a DOI, and n is the number of bytes written.
func Process(inPath, outPath string) (dois []string, items []json.RawMessage, n int64, err error) {
	buf, err := readGzip(inPath)
	if err != nil {
		return nil, nil, 0, err
	}
	// Validate that the payload is a single well-formed JSON value. json.Valid
	// checks syntactic correctness without interpreting values.
	if !json.Valid(buf) {
		return nil, nil, 0, fmt.Errorf("%s: decompressed payload is not valid JSON", inPath)
	}
	var doc struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(buf, &doc); err != nil {
		return nil, nil, 0, fmt.Errorf("parse %s: %w", inPath, err)
	}

	var w bytes.Buffer
	for _, item := range doc.Items {
		if doi := readDOI(item); doi != "" {
			dois = append(dois, doi)
			items = append(items, item)
		}
		line := new(bytes.Buffer)
		if err := json.Compact(line, item); err != nil {
			return nil, nil, 0, fmt.Errorf("compact item in %s: %w", inPath, err)
		}
		w.Write(line.Bytes())
		w.WriteByte('\n')
	}
	if err := atomicWrite(outPath, w.Bytes(), 0o644); err != nil {
		return nil, nil, 0, fmt.Errorf("write %s: %w", outPath, err)
	}
	return dois, items, int64(w.Len()), nil
}

// readDOI returns the DOI field of a single item, or "" if absent.
func readDOI(item json.RawMessage) string {
	var d struct {
		DOI string `json:"DOI"`
	}
	if err := json.Unmarshal(item, &d); err != nil {
		return ""
	}
	return pid.Normalize(d.DOI)
}

// Files returns an ordered list of every input file in dir. A file qualifies
// if its name ends in ".json.gz" (e.g. "5.json.gz") or ".json" (e.g.
// "10.json").
func Files(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read dir %s: %w", dir, err)
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".json.gz") {
			files = append(files, filepath.Join(dir, name))
		}
	}
	return files, nil
}

// BaseName derives the output filename (a trailing .gz is stripped) for a given
// input path, e.g. "/data/5.json.gz" -> "5.json".
func BaseName(inPath string) string {
	return strings.TrimSuffix(filepath.Base(inPath), ".gz")
}

func readGzip(path string) ([]byte, error) {
	in, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return nil, fmt.Errorf("gzip %s: %w", path, err)
	}
	defer gz.Close()
	buf, err := io.ReadAll(gz)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return buf, nil
}

// atomicWrite writes data to path, creating the parent directory if needed,
// writing to a temp file in the same directory, then renaming into place.
func atomicWrite(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// WriteParquet reads an NDJSON file (one JSON object per line) and writes all
// records as a single consolidated Parquet file at path+".parquet".
func WriteParquet(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}

	lines := bytes.Split(data, []byte{'\n'})
	var records []pq.Record
	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(line, &raw); err != nil {
			continue
		}
		r := pq.NewRecord(raw)
		records = append(records, r)
	}

	if len(records) == 0 {
		return nil
	}

	buf := &bytes.Buffer{}
	writer := parquet.NewWriter(buf)
	for i := range records {
		if err := writer.Write(&records[i]); err != nil {
			return fmt.Errorf("write parquet: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("close parquet: %w", err)
	}

	pPath := path + ".parquet"
	return atomicWrite(pPath, buf.Bytes(), 0o644)
}
