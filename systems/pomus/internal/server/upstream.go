package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound is returned when an upstream service reports the CROID as
// unknown (HTTP 404).
var ErrNotFound = errors.New("not found")

// Upstreams holds the base URLs of the services pomus reads from: aquilo
// (metadata), gleba (statistics), nexus (relationships), croid (identifier
// resolution).
type Upstreams struct {
	aquilo string
	gleba  string
	nexus  string
	croid  string
	client *http.Client
}

// NewUpstreams builds Upstreams from base URLs; trailing slashes are
// trimmed.
func NewUpstreams(aquilo, gleba, nexus, croid string) *Upstreams {
	return &Upstreams{
		aquilo: strings.TrimRight(aquilo, "/"),
		gleba:  strings.TrimRight(gleba, "/"),
		nexus:  strings.TrimRight(nexus, "/"),
		croid:  strings.TrimRight(croid, "/"),
		client: &http.Client{Timeout: 5 * time.Second},
	}
}

// Article is the nauvis record aquilo serves for one CROID. Record is the
// full Crossref JSON as stored by vulcanus.
type Article struct {
	DOI              string
	Record           string
	FunderNames      []string
	AffiliationNames []string
}

// Stats is the gleba citation statistic for one CROID.
type Stats struct {
	CitedBy int64
}

// Dataset is the fulgora dataset record aquilo serves for one CROID.
type Dataset struct {
	Source       string
	Version      string
	CollectedAt  string
	InitialInput string
	Output       string
}

// Entity is the fulgora entity record aquilo serves for one CROID — e.g. one
// ROR organization per ROR ID. Name, Country and Status are enriched by
// aquilo from the vulcanus ror table for ROR entities.
type Entity struct {
	Croid    string
	Source   string
	EntityID string
	Name     string
	Country  string
	Status   string
}

// Evidence is the provenance nexus recorded for a relationship: the fulgora
// dataset the match was derived from. Nil when nexus holds no provenance.
type Evidence struct {
	Source         string
	DatasetVersion string
	DatasetCroid   string
}

// Relationship is one nexus edge involving the queried CROID: the
// relationship type, the other CROID, and the dataset it was derived from
// (when nexus recorded provenance).
type Relationship struct {
	Relationship string
	RelatedCroid string
	Evidence     *Evidence
}

// Article fetches the article record from aquilo.
func (u *Upstreams) Article(ctx context.Context, croid string) (*Article, error) {
	var resp struct {
		DOI              string   `json:"doi"`
		Record           string   `json:"record"`
		FunderNames      []string `json:"funder_names"`
		AffiliationNames []string `json:"affiliation_names"`
	}
	if err := u.getJSON(ctx, u.aquilo+"/croid/"+url.PathEscape(croid), &resp); err != nil {
		return nil, err
	}
	return &Article{
		DOI:              resp.DOI,
		Record:           resp.Record,
		FunderNames:      resp.FunderNames,
		AffiliationNames: resp.AffiliationNames,
	}, nil
}

// Stats fetches the citation statistic from gleba.
func (u *Upstreams) Stats(ctx context.Context, croid string) (*Stats, error) {
	var resp struct {
		CitedBy int64 `json:"cited_by"`
	}
	if err := u.getJSON(ctx, u.gleba+"/stats/"+url.PathEscape(croid), &resp); err != nil {
		return nil, err
	}
	return &Stats{CitedBy: resp.CitedBy}, nil
}

// MemberHit is one member matching a participation search.
type MemberHit struct {
	ID      int64
	Name    string
	Records int64
}

// MemberTypeCount is the record count of one work type in one period.
type MemberTypeCount struct {
	Type    string
	Records int64
}

// MemberYearCount is the record count of one issued year.
type MemberYearCount struct {
	Year    int
	Records int64
}

// MemberCoverageScore is the score of one key metadata element: how many
// records of the selection carry it, over how many in total.
type MemberCoverageScore struct {
	Element string
	Present int64
	Total   int64
}

// MemberReport is one member's participation report as gleba serves it:
// identity, record counts per period, work types per period, issued years,
// and coverage per period and work type.
type MemberReport struct {
	ID       int64
	Name     string
	Location string
	Prefixes []string
	Counts   map[string]int64
	Types    map[string][]MemberTypeCount
	Years    []MemberYearCount
	Coverage map[string]map[string][]MemberCoverageScore
}

// SearchMembers fetches the participation member search from gleba: q
// matches member ids, names and DOI prefixes; an empty q returns the
// members with the most records.
func (u *Upstreams) SearchMembers(ctx context.Context, q string, limit int) ([]MemberHit, error) {
	target := u.gleba + "/members?" + url.Values{
		"q":     {q},
		"limit": {strconv.Itoa(limit)},
	}.Encode()
	var resp struct {
		Members []struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Records int64  `json:"records"`
		} `json:"members"`
	}
	if err := u.getJSON(ctx, target, &resp); err != nil {
		return nil, err
	}
	out := make([]MemberHit, 0, len(resp.Members))
	for _, m := range resp.Members {
		out = append(out, MemberHit{ID: m.ID, Name: m.Name, Records: m.Records})
	}
	return out, nil
}

// MemberReport fetches one member's participation report from gleba.
func (u *Upstreams) MemberReport(ctx context.Context, id int64) (*MemberReport, error) {
	var resp struct {
		ID       int64            `json:"id"`
		Name     string           `json:"name"`
		Location string           `json:"location"`
		Prefixes []string         `json:"prefixes"`
		Counts   map[string]int64 `json:"counts"`
		Types    map[string][]struct {
			Type    string `json:"type"`
			Records int64  `json:"records"`
		} `json:"types"`
		Years []struct {
			Year    int   `json:"year"`
			Records int64 `json:"records"`
		} `json:"years"`
		Coverage map[string]map[string][]struct {
			Element string `json:"element"`
			Present int64  `json:"present"`
			Total   int64  `json:"total"`
		} `json:"coverage"`
	}
	if err := u.getJSON(ctx, u.gleba+"/members/"+strconv.FormatInt(id, 10), &resp); err != nil {
		return nil, err
	}
	rep := &MemberReport{
		ID:       resp.ID,
		Name:     resp.Name,
		Location: resp.Location,
		Prefixes: resp.Prefixes,
		Counts:   resp.Counts,
		Types:    map[string][]MemberTypeCount{},
		Coverage: map[string]map[string][]MemberCoverageScore{},
	}
	for period, ts := range resp.Types {
		for _, t := range ts {
			rep.Types[period] = append(rep.Types[period], MemberTypeCount{Type: t.Type, Records: t.Records})
		}
	}
	for _, y := range resp.Years {
		rep.Years = append(rep.Years, MemberYearCount{Year: y.Year, Records: y.Records})
	}
	for period, byType := range resp.Coverage {
		inner := map[string][]MemberCoverageScore{}
		for typ, scores := range byType {
			for _, sc := range scores {
				inner[typ] = append(inner[typ], MemberCoverageScore{Element: sc.Element, Present: sc.Present, Total: sc.Total})
			}
		}
		rep.Coverage[period] = inner
	}
	return rep, nil
}

// Dataset fetches the dataset record from aquilo (which reads fulgora).
func (u *Upstreams) Dataset(ctx context.Context, croid string) (*Dataset, error) {
	var resp struct {
		Source       string `json:"source"`
		Version      string `json:"version"`
		CollectedAt  string `json:"collected_at"`
		InitialInput string `json:"initial_input"`
		Output       string `json:"output"`
	}
	if err := u.getJSON(ctx, u.aquilo+"/dataset/"+url.PathEscape(croid), &resp); err != nil {
		return nil, err
	}
	return &Dataset{
		Source:       resp.Source,
		Version:      resp.Version,
		CollectedAt:  resp.CollectedAt,
		InitialInput: resp.InitialInput,
		Output:       resp.Output,
	}, nil
}

// Entity fetches the entity record from aquilo (which reads fulgora).
func (u *Upstreams) Entity(ctx context.Context, croid string) (*Entity, error) {
	var resp struct {
		Croid    string `json:"croid"`
		Source   string `json:"source"`
		EntityID string `json:"entity_id"`
		Name     string `json:"name"`
		Country  string `json:"country"`
		Status   string `json:"status"`
	}
	if err := u.getJSON(ctx, u.aquilo+"/entity/"+url.PathEscape(croid), &resp); err != nil {
		return nil, err
	}
	return &Entity{
		Croid:    resp.Croid,
		Source:   resp.Source,
		EntityID: resp.EntityID,
		Name:     resp.Name,
		Country:  resp.Country,
		Status:   resp.Status,
	}, nil
}

// EntityCroid fetches the CROID nexus resolved for one fulgora entity
// identifier — e.g. a roster member by member id.
func (u *Upstreams) EntityCroid(ctx context.Context, source, entityID string) (string, error) {
	var resp struct {
		Croid string `json:"croid"`
	}
	target := u.nexus + "/entity/" + url.PathEscape(source) + "/" + url.PathEscape(entityID)
	if err := u.getJSON(ctx, target, &resp); err != nil {
		return "", err
	}
	return resp.Croid, nil
}

// IdentityCroid fetches the CROID croid minted for one research-object
// identity: the DOI of an article (DOI/nauvis), a ROR organization
// (ror/fulgora), a roster member (member_info/fulgora), or a retraction
// notice (retractionwatch/fulgora). The value is percent-encoded so DOIs and
// ROR URLs carrying "/" survive as one path segment.
func (u *Upstreams) IdentityCroid(ctx context.Context, croType, system, value string) (string, error) {
	var resp struct {
		Croid string `json:"croid"`
	}
	target := u.croid + "/identity/" + url.PathEscape(croType) + "/" + url.PathEscape(system) + "/" + url.PathEscape(value)
	if err := u.getJSON(ctx, target, &resp); err != nil {
		return "", err
	}
	return resp.Croid, nil
}

// Relationships fetches one page of relationship edges from nexus: limit
// edges starting at offset, plus the total nexus holds for the CROID.
func (u *Upstreams) Relationships(ctx context.Context, croid string, limit, offset int) ([]Relationship, int, error) {
	var resp struct {
		Total   int `json:"total"`
		Entries []struct {
			Relationship string `json:"relationship"`
			RelatedCroid string `json:"related_croid"`
			Evidence     *struct {
				Source         string `json:"source"`
				DatasetVersion string `json:"dataset_version"`
				DatasetCroid   string `json:"dataset_croid"`
			} `json:"evidence"`
		} `json:"entries"`
	}
	target := fmt.Sprintf("%s/croid/%s?limit=%d&offset=%d", u.nexus, url.PathEscape(croid), limit, offset)
	if err := u.getJSON(ctx, target, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]Relationship, 0, len(resp.Entries))
	for _, r := range resp.Entries {
		rel := Relationship{
			Relationship: r.Relationship,
			RelatedCroid: r.RelatedCroid,
		}
		if r.Evidence != nil {
			rel.Evidence = &Evidence{
				Source:         r.Evidence.Source,
				DatasetVersion: r.Evidence.DatasetVersion,
				DatasetCroid:   r.Evidence.DatasetCroid,
			}
		}
		out = append(out, rel)
	}
	return out, resp.Total, nil
}

// getJSON GETs rawURL and decodes the JSON body into out. HTTP 404 maps to
// ErrNotFound; other non-200 responses, transport failures and malformed
// bodies are errors.
func (u *Upstreams) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	res, err := u.client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", rawURL, err)
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read %s: %w", rawURL, err)
	}
	if res.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: unexpected status %d", rawURL, res.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode %s: %w", rawURL, err)
	}
	return nil
}
