// Package ror implements the Fulgora source for the ROR (Research
// Organization Registry) data dump, served by the ror-data Zenodo community.
//
// The dump is refreshed at least monthly. CheckLatest asks the Zenodo API for
// the newest record in the community and its zip file; Process unpacks the
// downloaded zip into a versioned output directory.
//
// See the Zenodo community API:
//
//	https://zenodo.org/api/communities/ror-data/records?q=&sort=newest
//
// and the ROR data documentation:
//
//	https://ror.readme.io/docs/data-dump
package ror

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/nexus/fulgora/internal/output"
	"github.com/nexus/fulgora/internal/source"
)

const (
	name      = "ror"
	apiBase   = "https://zenodo.org"
	community = "ror-data"
)

// Source fetches and standardizes the ROR data dump.
type Source struct {
	apiBase string // overridable in tests
	client  *http.Client
}

// New returns a ROR source.
func New() *Source {
	return &Source{apiBase: apiBase, client: newClient(30 * time.Second)}
}

// NewWithAPIBase returns a ROR source whose API base is base (testing hook).
func NewWithAPIBase(base string) *Source {
	return &Source{apiBase: base, client: newClient(30 * time.Second)}
}

func newClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

// zenodoFile is one file entry in a Zenodo record.
type zenodoFile struct {
	Key   string `json:"key"`
	Links struct {
		Self     string `json:"self"`
		Download string `json:"download"`
	} `json:"links"`
}

// downloadLink returns the raw-byte URL for this file. The community-records
// view only exposes links.self (which already ends in /content); the record
// view exposes links.download. Prefer download when present.
func (f zenodoFile) downloadLink() string {
	if f.Links.Download != "" {
		return f.Links.Download
	}
	if f.Links.Self != "" {
		if strings.HasSuffix(f.Links.Self, "/content") {
			return f.Links.Self
		}
		return f.Links.Self + "/content"
	}
	return ""
}

// zenodoRecord is the subset of the Zenodo community-records hit we need.
type zenodoRecord struct {
	Files []zenodoFile `json:"files"`
}

// CheckLatest queries the Zenodo community API and returns the newest record's
// zip dump file. Process can only unpack the zip, so other file types on the
// record (csv, xml, json) are not usable and are skipped regardless of order.
func (s *Source) CheckLatest(ctx context.Context) (*source.Latest, error) {
	u := s.apiBase + "/api/communities/" + community + "/records?" +
		url.Values{"q": {}, "sort": {"newest"}}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ror: query zenodo: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ror: query zenodo: unexpected status %s", resp.Status)
	}

	var envelope struct {
		Hits struct {
			Hits []zenodoRecord `json:"hits"`
		} `json:"hits"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return nil, fmt.Errorf("ror: decode zenodo response: %w", err)
	}
	if len(envelope.Hits.Hits) == 0 {
		return nil, fmt.Errorf("ror: no records found in zenodo community %q", community)
	}

	rec := envelope.Hits.Hits[0] // newest record
	if len(rec.Files) == 0 {
		return nil, fmt.Errorf("ror: record %d has no files", len(rec.Files))
	}
	file, ok := findZipFile(rec.Files)
	if !ok {
		return nil, fmt.Errorf("ror: newest record has no .zip file among %d files", len(rec.Files))
	}
	if dl := file.downloadLink(); dl == "" {
		return nil, fmt.Errorf("ror: file %q has no download link", file.Key)
	}

	return &source.Latest{
		Version:  versionFromFilename(file.Key),
		URL:      file.downloadLink(),
		Filename: file.Key,
	}, nil
}

// findZipFile returns the first file whose key ends in .zip. Process only
// handles the zip dump, so csv/xml/json entries on the same record are not
// usable regardless of their position in the list.
func findZipFile(files []zenodoFile) (zenodoFile, bool) {
	for _, f := range files {
		if strings.HasSuffix(strings.ToLower(f.Key), ".zip") {
			return f, true
		}
	}
	return zenodoFile{}, false
}

// Process converts the ROR dump (the JSON entry of the raw zip at rawPath)
// into a single JSON file under outRoot named "ror-<version>.json" and returns
// its path. The CSV entry of the same dump is not written to the output.
func (s *Source) Process(ctx context.Context, version, rawPath, outRoot string) (string, error) {
	if version == "" {
		return "", fmt.Errorf("ror: empty version")
	}

	data, err := zipJSONFrom(rawPath)
	if err != nil {
		return "", fmt.Errorf("ror: read json from zip %s: %w", rawPath, err)
	}

	var rows []json.RawMessage
	if err := json.Unmarshal(data, &rows); err != nil {
		return "", fmt.Errorf("ror: parse ror dump: %w", err)
	}

	return output.JSONFile(rows, outRoot, fmt.Sprintf("ror-%s", version))
}

// Name implements source.Source.
func (s *Source) Name() string { return name }

// versionFromFilename extracts the version label from a ROR dump filename.
// "v1.34-2023-10-12-ror-data.zip" -> "1.34". Only a known dump extension
// (.zip/.xml/.csv) is stripped so plain labels like "1.63" survive intact.
func versionFromFilename(name string) string {
	base := filepath.Base(name)
	for _, ext := range []string{".zip", ".xml", ".csv"} {
		if strings.HasSuffix(base, ext) {
			base = strings.TrimSuffix(base, ext)
			break
		}
	}
	base = strings.TrimPrefix(base, "v")
	if i := strings.Index(base, "-"); i > 0 {
		return base[:i]
	}
	return base
}

// zipJSONFrom returns the content of the JSON (.json) entry of the raw ROR dump
// at zipPath. The dataset ships as both JSON and CSV; the JSON entry is the
// canonical structure, so the CSV entry is ignored.
func zipJSONFrom(zipPath string) ([]byte, error) {
	f, err := zipOpenEntry(zipPath, func(name string) bool {
		return strings.HasSuffix(name, ".json")
	})
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, fmt.Errorf("empty json entry")
	}
	return b, nil
}

// zipOpenEntry opens the first entry of zipPath whose name passes keep, or an
// error if there is none. It refuses entries that would escape the target.
func zipOpenEntry(zipPath string, keep func(string) bool) (io.ReadCloser, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("ror: open zip %s: %w", zipPath, err)
	}
	for _, e := range r.File {
		if keep(e.Name) {
			rc, err := e.Open()
			if err != nil {
				r.Close()
				return nil, err
			}
			return rc, nil
		}
	}
	r.Close()
	return nil, fmt.Errorf("ror: no matching entry in %s", zipPath)
}

// ROROrganization captures the most important fields from a ROR organization
// record. The column names match what vulcanus denormalizes into its ror
// table (ror_id, country, status, names).
type ROROrganization struct {
	ID          string            `parquet:"ror_id,optional"`
	Name        string            `parquet:"name,optional"`
	Country     string            `parquet:"country,optional"`
	Status      string            `parquet:"status,optional"`
	Names       []string          `parquet:"names"`
	Types       []string          `parquet:"types"`
	Aliases     []string          `parquet:"aliases"`
	Acronym     string            `parquet:"acronym,optional"`
	Labels      []string          `parquet:"labels"`
	Links       []string          `parquet:"links"`
	ExternalIDs map[string]string `parquet:"external_ids"`
	Established int64             `parquet:"established,optional"`
}

// ConvertParquet converts the ROR NDJSON output to Parquet bytes. The NDJSON
// lines are raw ROR dump records: names is an array of {value, types, lang}
// objects, the country code lives under locations[0].geonames_details, links
// is an array of {type, value} objects, external_ids an array of
// {type, all, preferred} objects, and the founding year is the integer
// "established".
func (s *Source) ConvertParquet(data []byte) ([]byte, error) {
	// Parse NDJSON (one JSON object per line).
	lines := bytes.Split(data, []byte{'\n'})
	var rawArray []json.RawMessage
	for _, line := range lines {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		rawArray = append(rawArray, json.RawMessage(line))
	}
	if len(rawArray) == 0 {
		return nil, nil
	}

	var rows []ROROrganization
	for _, raw := range rawArray {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			continue
		}
		rows = append(rows, orgFrom(obj))
	}

	if len(rows) == 0 {
		return nil, nil
	}
	return marshalRows(rows)
}

// EntityIDs implements source.EntityIDSource: it returns the ROR ID (the
// dump's "id" field) of every organization record in the NDJSON output,
// deduplicated, in file order. Records that do not parse or have no id are
// skipped, mirroring ConvertParquet.
func (s *Source) EntityIDs(data []byte) ([]string, error) {
	var ids []string
	seen := make(map[string]bool)
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(line, &obj); err != nil {
			continue
		}
		id := strField(obj, "id")
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

// dumpName is one entry of a ROR record's names array.
type dumpName struct {
	Value string   `json:"value"`
	Types []string `json:"types"`
}

// dumpLocation is one entry of a ROR record's locations array; only the first
// location's country code is kept.
type dumpLocation struct {
	GeonamesDetails struct {
		CountryCode string `json:"country_code"`
	} `json:"geonames_details"`
}

// dumpLink is one entry of a ROR record's links array.
type dumpLink struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// dumpExternalID is one entry of a ROR record's external_ids array. A null
// "preferred" unmarshals to the empty string.
type dumpExternalID struct {
	Type      string   `json:"type"`
	All       []string `json:"all"`
	Preferred string   `json:"preferred"`
}

// orgFrom maps one raw ROR dump record onto a Parquet row.
func orgFrom(obj map[string]json.RawMessage) ROROrganization {
	r := ROROrganization{
		ID:     strField(obj, "id"),
		Status: strField(obj, "status"),
		Types:  strArray(obj, "types"),
	}

	// Names: the display name is the first ror_display entry, falling back to
	// the first label; acronym/alias/label entries are kept separately, and
	// every name value is kept in Names.
	var names []dumpName
	if err := unmarshalField(obj, "names", &names); err == nil {
		var display, label string
		for _, n := range names {
			if n.Value == "" {
				continue
			}
			r.Names = append(r.Names, n.Value)
			if hasType(n.Types, "ror_display") && display == "" {
				display = n.Value
			}
			if hasType(n.Types, "acronym") && r.Acronym == "" {
				r.Acronym = n.Value
			}
			if hasType(n.Types, "label") {
				r.Labels = append(r.Labels, n.Value)
				if label == "" {
					label = n.Value
				}
			}
			if hasType(n.Types, "alias") {
				r.Aliases = append(r.Aliases, n.Value)
			}
		}
		if display != "" {
			r.Name = display
		} else {
			r.Name = label
		}
	}

	// Country: the first location's geonames country code.
	var locs []dumpLocation
	if err := unmarshalField(obj, "locations", &locs); err == nil && len(locs) > 0 {
		r.Country = locs[0].GeonamesDetails.CountryCode
	}

	// Links: keep the values.
	var links []dumpLink
	if err := unmarshalField(obj, "links", &links); err == nil {
		for _, l := range links {
			if l.Value != "" {
				r.Links = append(r.Links, l.Value)
			}
		}
	}

	// External IDs: type -> preferred id, falling back to the first "all" id.
	var extIDs []dumpExternalID
	if err := unmarshalField(obj, "external_ids", &extIDs); err == nil {
		for _, e := range extIDs {
			if e.Type == "" {
				continue
			}
			id := e.Preferred
			if id == "" && len(e.All) > 0 {
				id = e.All[0]
			}
			if id != "" {
				if r.ExternalIDs == nil {
					r.ExternalIDs = map[string]string{}
				}
				r.ExternalIDs[e.Type] = id
			}
		}
	}

	// Established: founding year; absent or null leaves 0, written as NULL.
	unmarshalField(obj, "established", &r.Established)

	return r
}

// unmarshalField unmarshals obj[key] into v; it returns an error when the key
// is missing or the value does not fit v.
func unmarshalField(obj map[string]json.RawMessage, key string, v any) error {
	val, ok := obj[key]
	if !ok {
		return fmt.Errorf("ror: missing key %q", key)
	}
	return json.Unmarshal(val, v)
}

func hasType(types []string, want string) bool {
	for _, t := range types {
		if t == want {
			return true
		}
	}
	return false
}

// strField and strArray are shared helpers used by ConvertParquet.

func strField(obj map[string]json.RawMessage, key string) string {
	val, ok := obj[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(val, &s); err != nil {
		return ""
	}
	return s
}

func strArray(obj map[string]json.RawMessage, key string) []string {
	val, ok := obj[key]
	if !ok {
		return nil
	}
	var arr []string
	if err := json.Unmarshal(val, &arr); err != nil {
		return nil
	}
	return arr
}

func marshalRows(rows interface{}) ([]byte, error) {
	buf := &bytes.Buffer{}
	w := parquet.NewWriter(buf)
	switch v := rows.(type) {
	case []ROROrganization:
		for i := range v {
			if err := w.Write(&v[i]); err != nil {
				return nil, err
			}
		}
	default:
		return nil, fmt.Errorf("marshalRows: unknown row type %T", rows)
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func safeJoin(outDir, name string) (string, error) {
	target := filepath.Join(outDir, name)
	rel, err := filepath.Rel(outDir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("ror: unsafe zip entry %q", name)
	}
	return target, nil
}
