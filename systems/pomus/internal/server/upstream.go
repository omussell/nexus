package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrNotFound is returned when an upstream service reports the CROID as
// unknown (HTTP 404).
var ErrNotFound = errors.New("not found")

// Upstreams holds the base URLs of the services pomus reads article data
// from: aquilo (metadata), gleba (statistics), nexus (relationships).
type Upstreams struct {
	aquilo string
	gleba  string
	nexus  string
	client *http.Client
}

// NewUpstreams builds Upstreams from base URLs; trailing slashes are
// trimmed.
func NewUpstreams(aquilo, gleba, nexus string) *Upstreams {
	return &Upstreams{
		aquilo: strings.TrimRight(aquilo, "/"),
		gleba:  strings.TrimRight(gleba, "/"),
		nexus:  strings.TrimRight(nexus, "/"),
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
// relationship type, the other CROID, when it was recorded, and the dataset
// it was derived from (when nexus recorded provenance).
type Relationship struct {
	Relationship string
	RelatedCroid string
	CreatedAt    string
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

// Relationships fetches the relationship edges from nexus.
func (u *Upstreams) Relationships(ctx context.Context, croid string) ([]Relationship, error) {
	var resp []struct {
		Relationship string `json:"relationship"`
		RelatedCroid string `json:"related_croid"`
		CreatedAt    string `json:"created_at"`
		Evidence     *struct {
			Source         string `json:"source"`
			DatasetVersion string `json:"dataset_version"`
			DatasetCroid   string `json:"dataset_croid"`
		} `json:"evidence"`
	}
	if err := u.getJSON(ctx, u.nexus+"/croid/"+url.PathEscape(croid), &resp); err != nil {
		return nil, err
	}
	out := make([]Relationship, 0, len(resp))
	for _, r := range resp {
		rel := Relationship{
			Relationship: r.Relationship,
			RelatedCroid: r.RelatedCroid,
			CreatedAt:    r.CreatedAt,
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
	return out, nil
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
