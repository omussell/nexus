// Package memberinfo implements the Fulgora source for the Crossref member
// roster, "member_info": the member identities Crossref serves from its REST
// API (https://api.crossref.org/members), one page per request, walked with
// the API's cursor pagination — the first request uses cursor=*, and each
// response's next-cursor is passed as the cursor parameter of the next
// request until the roster is exhausted.
//
// The roster has no version of its own; the collection date (UTC, ISO 8601,
// e.g. "2026-12-31") labels the version. The collector downloads the first
// page (the raw initial input); Process continues the walk from that page's
// next-cursor and records every member into a single NDJSON file. Only the
// member identities are kept — id, primary name, names, location, and DOI
// prefixes — not the Crossref statistics the API bundles with each member.
package memberinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/nexus/fulgora/internal/output"
	"github.com/nexus/fulgora/internal/source"
)

const (
	name        = "member_info"
	rowsPerPage = 1000
	// maxPages bounds the cursor walk so a broken next-cursor loop can never
	// run forever; the roster is around 35 pages at 1000 members per page.
	maxPages = 500
)

// Source fetches and standardizes the Crossref member roster.
type Source struct {
	apiBase string // API base URL, overridable in tests
	client  *http.Client
}

// New returns a member_info source against the live Crossref API.
func New() *Source {
	return &Source{
		apiBase: "https://api.crossref.org",
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

// NewWithAPIBase returns a source whose API base is base (testing hook).
func NewWithAPIBase(base string) *Source {
	return &Source{apiBase: base, client: &http.Client{Timeout: 30 * time.Second}}
}

// Name returns the source identifier, "member_info".
func (s *Source) Name() string { return name }

// Member is one Crossref member as recorded in the member_info dataset.
type Member struct {
	ID          int64    `json:"id"`
	PrimaryName string   `json:"primary-name"`
	Names       []string `json:"names,omitempty"`
	Location    string   `json:"location,omitempty"`
	Prefixes    []string `json:"prefixes,omitempty"`
}

// CheckLatest reports the version as the current UTC date and the download
// URL as the first page of the cursor walk. The roster is live data with no
// version of its own, so the date labels the collection: a fetch on a day
// already collected is skipped.
func (s *Source) CheckLatest(ctx context.Context) (*source.Latest, error) {
	return &source.Latest{
		Version:  time.Now().UTC().Format("2006-01-02"),
		URL:      fmt.Sprintf("%s/members?rows=%d&cursor=*", s.apiBase, rowsPerPage),
		Filename: "members.json",
	}, nil
}

// membersPage is one page of the members API response: the cursor that
// continues the walk and the members it carries.
type membersPage struct {
	Message struct {
		NextCursor string   `json:"next-cursor"`
		Items      []Member `json:"items"`
	} `json:"message"`
}

// Process reads the first page the collector downloaded (rawPath), follows
// its next-cursor through the rest of the roster, and writes every member
// into a single NDJSON file under outRoot.
func (s *Source) Process(ctx context.Context, version, rawPath, outRoot string) (string, error) {
	raw, err := os.ReadFile(rawPath)
	if err != nil {
		return "", fmt.Errorf("memberinfo: read raw page: %w", err)
	}

	var page membersPage
	if err := json.Unmarshal(raw, &page); err != nil {
		return "", fmt.Errorf("memberinfo: decode raw page: %w", err)
	}

	members := page.Message.Items
	cursor := page.Message.NextCursor
	for i := 0; cursor != "" && i < maxPages; i++ {
		next, err := s.fetchPage(ctx, cursor)
		if err != nil {
			return "", err
		}
		members = append(members, next.Message.Items...)
		cursor = next.Message.NextCursor
	}
	if cursor != "" {
		return "", fmt.Errorf("memberinfo: cursor walk hit the %d page limit", maxPages)
	}

	return output.JSONFile(members, outRoot, name+"-"+version)
}

// fetchPage fetches one page of the roster at cursor.
func (s *Source) fetchPage(ctx context.Context, cursor string) (*membersPage, error) {
	u := fmt.Sprintf("%s/members?rows=%d&cursor=%s", s.apiBase, rowsPerPage, url.QueryEscape(cursor))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "fulgora (nexus dataset collection)")

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("memberinfo: fetch page: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("memberinfo: fetch page: unexpected status %s", resp.Status)
	}

	var page membersPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		return nil, fmt.Errorf("memberinfo: decode page: %w", err)
	}
	return &page, nil
}

// memberRow is the Parquet schema of the member_info dataset.
type memberRow struct {
	ID          int64    `parquet:"id"`
	PrimaryName string   `parquet:"primary_name"`
	Names       []string `parquet:"names"`
	Location    string   `parquet:"location,optional"`
	Prefixes    []string `parquet:"prefixes"`
}

// ConvertParquet converts the member_info NDJSON output into Parquet bytes.
func (s *Source) ConvertParquet(data []byte) ([]byte, error) {
	members, err := parseNDJSON(data)
	if err != nil {
		return nil, err
	}
	if len(members) == 0 {
		return nil, nil
	}

	rows := make([]memberRow, 0, len(members))
	for _, m := range members {
		rows = append(rows, memberRow{
			ID:          m.ID,
			PrimaryName: m.PrimaryName,
			Names:       m.Names,
			Location:    m.Location,
			Prefixes:    m.Prefixes,
		})
	}

	buf := &bytes.Buffer{}
	w := parquet.NewWriter(buf)
	for i := range rows {
		if err := w.Write(&rows[i]); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EntityIDs implements source.EntityIDSource: it returns the member id of
// every member record in the NDJSON output, deduplicated, in file order.
func (s *Source) EntityIDs(data []byte) ([]string, error) {
	members, err := parseNDJSON(data)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(members))
	seen := make(map[int64]bool, len(members))
	for _, m := range members {
		if m.ID == 0 || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		ids = append(ids, strconv.FormatInt(m.ID, 10))
	}
	return ids, nil
}

// parseNDJSON parses the member_info NDJSON output, one member per line.
func parseNDJSON(data []byte) ([]Member, error) {
	var members []Member
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var m Member
		if err := json.Unmarshal(line, &m); err != nil {
			return nil, fmt.Errorf("memberinfo: decode member: %w", err)
		}
		members = append(members, m)
	}
	return members, nil
}