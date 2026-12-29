// Package parquet converts Crossref work JSON into Parquet format.
package parquet

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/parquet-go/parquet-go"
)

// Convert converts a single Crossref work JSON object into Parquet bytes.
// It extracts the most commonly queried fields and writes a single-record
// Parquet file in memory, returning it as []byte.
func Convert(jsonBytes []byte) ([]byte, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(jsonBytes, &raw); err != nil {
		return nil, err
	}
	r := NewRecord(raw)
	return MarshalRecord(&r)
}

// MarshalRecord serializes a single Record to parquet bytes.
func MarshalRecord(r *Record) ([]byte, error) {
	buf := &bytes.Buffer{}
	writer := parquet.NewWriter(buf)
	if err := writer.Write(r); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Record is a single row in the nauvis parquet file, representing a Crossref work.
type Record struct {
	DOI               *string  `parquet:"doi,optional"`
	Abstract          *string  `parquet:"abstract,optional"`
	Title             *string  `parquet:"title,optional"`
	GroupTitle        []string `parquet:"group_title"`
	Type              *string  `parquet:"type,optional"`
	Publisher         *string  `parquet:"publisher,optional"`
	Created           *string  `parquet:"created,optional"`
	Published         *string  `parquet:"published,optional"`
	Updated           *string  `parquet:"updated,optional"`
	AuthorName        []string `parquet:"author_name"`
	AuthorGiven       []string `parquet:"author_given"`
	AuthorFamily      []string `parquet:"author_family"`
	AuthorAffiliation []string `parquet:"author_affiliation"`
	AuthorID          []string `parquet:"author_id"`
	FunderName        []string `parquet:"funder_name"`
	FunderDOI         []string `parquet:"funder_doi"`
	ReferenceCount    *int32   `parquet:"reference_count,optional"`
	IsReferencedBy    *int32   `parquet:"is_referenced_by_count,optional"`
	DOIAssertedBy     *string  `parquet:"doi_asserted_by,optional"`
	Language          *string  `parquet:"language,optional"`
	Volume            *string  `parquet:"volume,optional"`
	Issue             *string  `parquet:"issue,optional"`
	Page              *string  `parquet:"page,optional"`
	ISSN              []string `parquet:"issn"`
	ContainerTitle    []string `parquet:"container_title"`
	PublishedPrint    *string  `parquet:"published_print,optional"`
	PublishedOnline   *string  `parquet:"published_online,optional"`
	Subject           []string `parquet:"subject"`
}

// NewRecord creates a Record from a Crossref work JSON object.
func NewRecord(raw map[string]json.RawMessage) Record {
	return Record{
		DOI:               strPtr(getStr(raw, "DOI")),
		Abstract:          strPtr(getStr(raw, "abstract")),
		Title:             strPtr(getTitle(raw)),
		GroupTitle:        getStrArray(raw, "group-title"),
		Type:              strPtr(getStr(raw, "type")),
		Publisher:         strPtr(getStr(raw, "publisher")),
		Created:           strPtr(getDate(raw, "created")),
		Published:         strPtr(getDate(raw, "issued")),
		Updated:           strPtr(getDate(raw, "updated")),
		AuthorName:        getAuthorNames(raw),
		AuthorGiven:       getAuthorField(raw, "author", "given"),
		AuthorFamily:      getAuthorField(raw, "author", "family"),
		AuthorAffiliation: getAuthorField(raw, "author", "affiliation"),
		AuthorID:          getAuthorField(raw, "author", "id"),
		FunderName:        getFunderField(raw, "funder", "name"),
		FunderDOI:         getFunderField(raw, "funder", "doi"),
		ReferenceCount:    int32Ptr(getInt64Opt(raw, "reference-count")),
		IsReferencedBy:    int32Ptr(getInt64Opt(raw, "is-referenced-by-count")),
		DOIAssertedBy:     strPtr(getStr(raw, "doi-asserted-by")),
		Language:          strPtr(getStr(raw, "language")),
		Volume:            strPtr(getStr(raw, "volume")),
		Issue:             strPtr(getStr(raw, "issue")),
		Page:              strPtr(getStr(raw, "page")),
		ISSN:              getStrArray(raw, "ISSN"),
		ContainerTitle:    getStrArray(raw, "container-title"),
		PublishedPrint:    strPtr(getDate(raw, "published-print")),
		PublishedOnline:   strPtr(getDate(raw, "published-online")),
		Subject:           getStrArray(raw, "subject"),
	}
}

// getTitle returns the title of a work. Crossref records store it either as a
// plain string or as an array of strings (the snapshot files use the array
// form); both are accepted and the first entry is used.
func getTitle(raw map[string]json.RawMessage) string {
	val, ok := raw["title"]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(val, &s); err == nil {
		return s
	}
	var arr []string
	if err := json.Unmarshal(val, &arr); err == nil && len(arr) > 0 {
		return arr[0]
	}
	return ""
}

// getStrArray extracts a string array from raw.
func getStrArray(raw map[string]json.RawMessage, key string) []string {
	val, ok := raw[key]
	if !ok {
		return nil
	}
	var arr []string
	if err := json.Unmarshal(val, &arr); err != nil {
		return nil
	}
	return arr
}

// --- helpers ---

func getStr(raw map[string]json.RawMessage, key string) string {
	val, ok := raw[key]
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(val, &s); err != nil {
		return ""
	}
	return s
}

// getDate extracts a date from a Crossref date object. Crossref dates carry a
// "date-time" string when available, but many (issued, published-print,
// published-online) only have "date-parts", which is rendered as
// YYYY[-MM[-DD]] here. A bare date string is also accepted.
func getDate(raw map[string]json.RawMessage, key string) string {
	val, ok := raw[key]
	if !ok {
		return ""
	}
	var date struct {
		DateTime  string  `json:"date-time"`
		DateParts [][]int `json:"date-parts"`
	}
	if err := json.Unmarshal(val, &date); err == nil {
		if date.DateTime != "" {
			return date.DateTime
		}
		if s := formatDateParts(date.DateParts); s != "" {
			return s
		}
	}
	// fallback: try raw string
	var s string
	if err := json.Unmarshal(val, &s); err == nil {
		return s
	}
	return ""
}

// formatDateParts renders a Crossref date-parts array as YYYY, YYYY-MM, or
// YYYY-MM-DD, omitting trailing components that are not present.
func formatDateParts(parts [][]int) string {
	if len(parts) == 0 || len(parts[0]) == 0 {
		return ""
	}
	p := parts[0]
	s := fmt.Sprintf("%04d", p[0])
	if len(p) > 1 && p[1] > 0 {
		s += fmt.Sprintf("-%02d", p[1])
		if len(p) > 2 && p[2] > 0 {
			s += fmt.Sprintf("-%02d", p[2])
		}
	}
	return s
}

// getAuthorNames returns a display name for every author: the Crossref "name"
// field when present, otherwise "given family".
func getAuthorNames(raw map[string]json.RawMessage) []string {
	val, ok := raw["author"]
	if !ok {
		return nil
	}
	var arr []struct {
		Name   string `json:"name"`
		Given  string `json:"given"`
		Family string `json:"family"`
	}
	if err := json.Unmarshal(val, &arr); err != nil {
		return nil
	}
	results := make([]string, 0, len(arr))
	for _, item := range arr {
		name := item.Name
		if name == "" {
			name = strings.TrimSpace(item.Given + " " + item.Family)
		}
		if name != "" {
			results = append(results, name)
		}
	}
	return results
}

// getAuthorField extracts a specific field from author array items.
func getAuthorField(raw map[string]json.RawMessage, key, field string) []string {
	val, ok := raw[key]
	if !ok {
		return nil
	}
	var arr []struct {
		Name        string `json:"name"`
		Given       string `json:"given"`
		Family      string `json:"family"`
		Affiliation []struct {
			Name string `json:"name"`
		} `json:"affiliation"`
		Orchid string `json:"ORCID"`
	}
	if err := json.Unmarshal(val, &arr); err != nil {
		return nil
	}
	results := make([]string, 0, len(arr))
	for _, item := range arr {
		switch field {
		case "name":
			if item.Name != "" {
				results = append(results, item.Name)
			}
		case "given":
			if item.Given != "" {
				results = append(results, item.Given)
			}
		case "family":
			if item.Family != "" {
				results = append(results, item.Family)
			}
		case "affiliation":
			var names []string
			for _, aff := range item.Affiliation {
				if aff.Name != "" {
					names = append(names, aff.Name)
				}
			}
			if len(names) > 0 {
				results = append(results, strings.Join(names, ", "))
			}
		case "id":
			if item.Orchid != "" {
				results = append(results, item.Orchid)
			}
		}
	}
	return results
}

// getFunderField extracts a specific field from funder array items.
func getFunderField(raw map[string]json.RawMessage, key, field string) []string {
	val, ok := raw[key]
	if !ok {
		return nil
	}
	var arr []struct {
		Name string `json:"name"`
		DOI  string `json:"DOI"`
	}
	if err := json.Unmarshal(val, &arr); err != nil {
		return nil
	}
	results := make([]string, 0, len(arr))
	for _, item := range arr {
		switch field {
		case "name":
			if item.Name != "" {
				results = append(results, item.Name)
			}
		case "doi":
			if item.DOI != "" {
				results = append(results, item.DOI)
			}
		}
	}
	return results
}

// int32Ptr converts an optional int64 to *int32. A missing or unparseable
// value becomes nil; a present zero is kept as a pointer to 0 so that "no
// data" and "zero citations" stay distinguishable.
func int32Ptr(n int64, ok bool) *int32 {
	if !ok {
		return nil
	}
	v := int32(n)
	return &v
}

// getInt64Opt extracts an int64 from raw, reporting whether the key was
// present and parseable.
func getInt64Opt(raw map[string]json.RawMessage, key string) (int64, bool) {
	val, ok := raw[key]
	if !ok {
		return 0, false
	}
	var n int64
	if err := json.Unmarshal(val, &n); err != nil {
		return 0, false
	}
	return n, true
}

// strPtr returns nil for an empty string so that absent values are stored as
// NULL rather than as empty strings in the optional Parquet columns.
func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
