package vulcanus

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// NumCoverageElements is the number of key metadata elements a
// participation report scores.
const NumCoverageElements = 11

// CoverageElements are the 11 key metadata elements a participation report
// scores, in report order. The identifiers match the coverage keys the
// Crossref participation report API uses.
var CoverageElements = []string{
	"references",
	"abstracts",
	"orcids",
	"affiliations",
	"ror-ids",
	"funders",
	"award-numbers",
	"update-policies",
	"resource-links",
	"licenses",
	"similarity-checking",
}

// ParticipationRecord is what gleba extracts from one nauvis record for a
// participation report: the member and work type the record belongs to, the
// year it was issued, and whether each of the 11 key metadata elements is
// present. Coverage is indexed by CoverageElements.
type ParticipationRecord struct {
	Member   int64
	Type     string
	Year     int
	Coverage [NumCoverageElements]bool
}

// participationJSON is the slice of a Crossref record the participation
// extraction reads.
type participationJSON struct {
	Member       string            `json:"member"`
	Type         string            `json:"type"`
	Issued       issuedJSON        `json:"issued"`
	Abstract     string            `json:"abstract"`
	Reference    []json.RawMessage `json:"reference"`
	Author       []authorJSON      `json:"author"`
	Funder       []funderJSON      `json:"funder"`
	Link         []linkJSON        `json:"link"`
	UpdatePolicy string            `json:"update-policy"`
	License      []json.RawMessage `json:"license"`
}

type issuedJSON struct {
	DateParts [][]int `json:"date-parts"`
}

type authorJSON struct {
	ORCID       string            `json:"ORCID"`
	Affiliation []json.RawMessage `json:"affiliation"`
}

type funderJSON struct {
	DOI   string   `json:"DOI"`
	Name  string   `json:"name"`
	Award []string `json:"award"`
}

type linkJSON struct {
	IntendedApplication string `json:"intended-application"`
}

// Participation returns the participation data of every nauvis record: the
// member, work type, and issued year of the record, and whether each of the
// 11 key metadata elements is present. Records without a member cannot be
// attributed to a report and are skipped; a record that fails to parse is
// skipped the same way.
func (s *Store) Participation(ctx context.Context) ([]ParticipationRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT CAST(record AS VARCHAR) FROM nauvis`)
	if err != nil {
		return nil, fmt.Errorf("query nauvis records: %w", err)
	}
	defer rows.Close()

	var out []ParticipationRecord
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if rec, ok := parseParticipation(raw); ok {
			out = append(out, rec)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// parseParticipation extracts one participation record from a nauvis record
// JSON. The second result is false when the record has no member, a member
// id that is not a number, or JSON that cannot be parsed.
func parseParticipation(raw []byte) (ParticipationRecord, bool) {
	var p participationJSON
	if err := json.Unmarshal(raw, &p); err != nil || p.Member == "" {
		return ParticipationRecord{}, false
	}
	memberID, err := strconv.ParseInt(p.Member, 10, 64)
	if err != nil {
		return ParticipationRecord{}, false
	}

	rec := ParticipationRecord{Member: memberID, Type: p.Type}
	if len(p.Issued.DateParts) > 0 && len(p.Issued.DateParts[0]) > 0 {
		rec.Year = p.Issued.DateParts[0][0]
	}

	c := &rec.Coverage
	c[elementIndex("references")] = len(p.Reference) > 0
	c[elementIndex("abstracts")] = p.Abstract != ""
	c[elementIndex("update-policies")] = p.UpdatePolicy != ""
	c[elementIndex("licenses")] = len(p.License) > 0

	for _, a := range p.Author {
		if a.ORCID != "" {
			c[elementIndex("orcids")] = true
		}
		if len(a.Affiliation) > 0 {
			c[elementIndex("affiliations")] = true
			for _, aff := range a.Affiliation {
				if hasRor(aff) {
					c[elementIndex("ror-ids")] = true
				}
			}
		}
	}
	for _, f := range p.Funder {
		if f.DOI != "" || f.Name != "" {
			c[elementIndex("funders")] = true
		}
		if len(f.Award) > 0 {
			c[elementIndex("award-numbers")] = true
		}
	}
	for _, l := range p.Link {
		switch l.IntendedApplication {
		case "text-mining":
			c[elementIndex("resource-links")] = true
		case "similarity-checking":
			c[elementIndex("similarity-checking")] = true
		}
	}
	return rec, true
}

// hasRor reports whether one affiliation entry carries a ROR ID: an id of
// type ROR in an affiliation object, or a ror.org URL in a plain-string
// affiliation.
func hasRor(entry json.RawMessage) bool {
	if len(entry) == 0 {
		return false
	}
	if entry[0] == '"' {
		var s string
		if json.Unmarshal(entry, &s) == nil {
			return strings.Contains(s, "ror.org")
		}
		return false
	}
	var obj struct {
		ID []struct {
			IDType string `json:"id-type"`
		} `json:"id"`
	}
	if json.Unmarshal(entry, &obj) != nil {
		return false
	}
	for _, id := range obj.ID {
		if strings.EqualFold(id.IDType, "ROR") {
			return true
		}
	}
	return false
}

// elementIndex returns the index of one coverage element, or -1 when the
// name is not one of the 11 elements.
func elementIndex(name string) int {
	for i, e := range CoverageElements {
		if e == name {
			return i
		}
	}
	return -1
}
