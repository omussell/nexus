// Package server implements the pomus HTTP service: server-rendered HTML
// pages for browsing the data produced by the nexus pipeline. The article
// page reads each section from the service that owns it at request time —
// aquilo for metadata, gleba for statistics, nexus for relationships — and
// degrades section by section when a service is unreachable.
package server

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Config holds the base URLs of the upstream services.
type Config struct {
	AquiloURL string // article metadata
	GlebaURL  string // citation statistics
	NexusURL  string // relationships
}

// Server is the pomus HTTP service.
type Server struct {
	up     *Upstreams
	tmpls  *template.Template
	static http.FileSystem
	logf   func(format string, args ...any)
}

// New parses the embedded templates and returns a ready Server. logf receives
// one line per request; it may be nil.
func New(cfg Config, logf func(format string, args ...any)) (*Server, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	tmpls, err := template.ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	return &Server{
		up:     NewUpstreams(cfg.AquiloURL, cfg.GlebaURL, cfg.NexusURL),
		tmpls:  tmpls,
		static: http.FS(static),
		logf:   logf,
	}, nil
}

// Handler returns the http.Handler exposing:
//
//	GET /                -> lookup home page
//	GET /croid           -> redirect to the canonical /croid/{croid} page
//	GET /croid/{croid}   -> the article page for one CROID, the dataset page
//	                       when the CROID is a fulgora dataset, or the entity
//	                       page when it is a fulgora entity record
//	GET /static/{file}   -> embedded styles and scripts
//	GET /healthz         -> liveness probe
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleHome)
	mux.HandleFunc("GET /croid", s.handleCroidRedirect)
	mux.HandleFunc("GET /croid/{croid}", s.handleCroid)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(s.static)))
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("/", s.handleNotFound)
	return withLogging(mux, s.logf)
}

// -- views --------------------------------------------------------------------

// section wraps one upstream fetch: Data when it succeeded, Missing when the
// service answered 404, Err otherwise.
type section[T any] struct {
	Data    T
	Err     string
	Missing bool
}

type croidView struct {
	Croid string
	Meta  section[metaView]
	Stats section[statsView]
	Rels  section[relsView]
}

type metaView struct {
	DOI          string
	Title        string
	Authors      string
	Container    string
	Publisher    string
	Issued       string
	Type         string
	Volume       string
	Issue        string
	Page         string
	URL          string
	Funders      string
	Affiliations string
	Raw          string
}

type statsView struct {
	CitedBy int64
}

type relsView struct {
	Edges []Relationship
}

type datasetView struct {
	Croid string
	Data  datasetData
	Rels  section[relsView]
}

type datasetData struct {
	Source       string
	Version      string
	CollectedAt  string
	InitialInput string
	Output       string
}

type entityView struct {
	Croid string
	Data  entityData
	Rels  section[relsView]
}

type entityData struct {
	Source   string
	EntityID string
	Name     string
	Country  string
	Status   string
}

// homeExample is one curated CROID linked from the home page, showcasing a
// page type and the relationship it carries.
type homeExample struct {
	Kind  string // page type: Article, Entity, Dataset
	Label string // human-readable name, shown before the CROID
	Croid string
	Note  string // what the page demonstrates
}

// homeExamples are the test CROIDs linked from the home page. They are stable
// fixtures in the local databases.
var homeExamples = []homeExample{
	{Kind: "Article", Label: "Funded article", Croid: "_NuKI31J0Nz5g42odvXxHtsV8vXnzM7a", Note: "is-funded-by · from ROR 2.17"},
	{Kind: "Article", Label: "Retracted article", Croid: "VHbh1Gj-YCYcA7MmPiN5BnQdtpLtZZwr", Note: "is-retracted-by · from Retraction Watch 2026-12-30"},
	{Kind: "Entity", Label: "Chinese National Natural Science Foundation", Croid: "I4CgtJuVPTb4vNpZmWvKus60oM1LSsWI", Note: "funder organisation · ROR"},
	{Kind: "Entity", Label: "Cariplo Foundation", Croid: "OZFf9vBJ7b5zHKUhVleUsf5TbZzb0sXQ", Note: "organisation · ROR"},
	{Kind: "Entity", Label: "Retraction notice", Croid: "-6r9mTZHPsLt7qTUpHi2STPfnrIaUsbs", Note: "retraction notice · 10.1105/tpc.15.00595"},
	{Kind: "Dataset", Label: "ROR 2.17", Croid: "YjK-YbgGERAeAntNFzsMz-Qw56BJfVeG", Note: "evidence source · is-funded-by"},
	{Kind: "Dataset", Label: "Retraction Watch 2026-12-30", Croid: "uSDOh1Y7jYq5tgGC-aJSy0_xNG7k1SzB", Note: "evidence source · is-retracted-by"},
}

type homeView struct {
	Examples []homeExample
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "home", homeView{Examples: homeExamples})
}

func (s *Server) handleCroidRedirect(w http.ResponseWriter, r *http.Request) {
	croid := r.URL.Query().Get("croid")
	if croid == "" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/croid/"+url.PathEscape(croid), http.StatusFound)
}

func (s *Server) handleCroid(w http.ResponseWriter, r *http.Request) {
	croid := r.PathValue("croid")
	ctx := r.Context()
	var (
		wg   sync.WaitGroup
		art  *Article
		aErr error
		ds   *Dataset
		ent  *Entity
		st   *Stats
		sErr error
		rels []Relationship
		rErr error
	)
	wg.Add(5)
	go func() { defer wg.Done(); art, aErr = s.up.Article(ctx, croid) }()
	go func() { defer wg.Done(); ds, _ = s.up.Dataset(ctx, croid) }()
	go func() { defer wg.Done(); ent, _ = s.up.Entity(ctx, croid) }()
	go func() { defer wg.Done(); st, sErr = s.up.Stats(ctx, croid) }()
	go func() { defer wg.Done(); rels, rErr = s.up.Relationships(ctx, croid) }()
	wg.Wait()

	// A CROID names one entity: an article when aquilo holds a nauvis
	// record, otherwise a fulgora dataset when the registry knows it,
	// otherwise a fulgora entity record (e.g. a ROR organization).
	// None of them (or all unreachable) falls back to the article page with
	// per-section notices.
	if art != nil {
		s.render(w, http.StatusOK, "croid", croidView{
			Croid: croid,
			Meta:  buildMeta(art, aErr),
			Stats: buildStats(st, sErr),
			Rels:  buildRels(rels, rErr),
		})
		return
	}
	if ds != nil {
		s.render(w, http.StatusOK, "dataset", datasetView{
			Croid: croid,
			Data: datasetData{
				Source:       ds.Source,
				Version:      ds.Version,
				CollectedAt:  ds.CollectedAt,
				InitialInput: ds.InitialInput,
				Output:       ds.Output,
			},
			Rels: buildRels(rels, rErr),
		})
		return
	}
	if ent != nil {
		s.render(w, http.StatusOK, "entity", entityView{
			Croid: croid,
			Data: entityData{
				Source:   ent.Source,
				EntityID: ent.EntityID,
				Name:     ent.Name,
				Country:  ent.Country,
				Status:   ent.Status,
			},
			Rels: buildRels(rels, rErr),
		})
		return
	}
	s.render(w, http.StatusOK, "croid", croidView{
		Croid: croid,
		Meta:  buildMeta(nil, aErr),
		Stats: buildStats(st, sErr),
		Rels:  buildRels(rels, rErr),
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleNotFound(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusNotFound, "404", nil)
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.tmpls.ExecuteTemplate(w, name, data); err != nil {
		s.logf("render %s: %v", name, err)
	}
}

// -- article page fetch ------------------------------------------------------

// classifyErr turns an upstream error into the section's Err/Missing state.
func classifyErr(err error) (errMsg string, notFound bool) {
	if errors.Is(err, ErrNotFound) {
		return "", true
	}
	return err.Error(), false
}

func buildMeta(art *Article, err error) section[metaView] {
	if err != nil {
		msg, nf := classifyErr(err)
		return section[metaView]{Err: msg, Missing: nf}
	}
	m := metaView{
		DOI:          art.DOI,
		Raw:          art.Record,
		Funders:      strings.Join(art.FunderNames, ", "),
		Affiliations: strings.Join(art.AffiliationNames, ", "),
	}
	var rec crossrefRecord
	if json.Unmarshal([]byte(art.Record), &rec) == nil {
		m.Title = strings.Join(rec.Title, "; ")
		m.Container = strings.Join(rec.ContainerTitle, "; ")
		m.Publisher = rec.Publisher
		m.Type = rec.Type
		m.URL = rec.URL
		m.Volume = rec.Volume
		m.Issue = rec.Issue
		m.Page = rec.Page
		m.Issued = formatIssued(rec.Issued.DateParts)
		names := make([]string, 0, len(rec.Author))
		for _, a := range rec.Author {
			switch {
			case a.Family != "" && a.Given != "":
				names = append(names, a.Family+", "+a.Given)
			case a.Family != "":
				names = append(names, a.Family)
			case a.Given != "":
				names = append(names, a.Given)
			}
		}
		m.Authors = strings.Join(names, ", ")
	}
	return section[metaView]{Data: m}
}

func buildStats(st *Stats, err error) section[statsView] {
	if err != nil {
		msg, nf := classifyErr(err)
		return section[statsView]{Err: msg, Missing: nf}
	}
	return section[statsView]{Data: statsView{CitedBy: st.CitedBy}}
}

func buildRels(rels []Relationship, err error) section[relsView] {
	if err != nil {
		msg, nf := classifyErr(err)
		return section[relsView]{Err: msg, Missing: nf}
	}
	return section[relsView]{Data: relsView{Edges: rels}}
}

// crossrefRecord is the subset of a Crossref record the page displays.
type crossrefRecord struct {
	Title  []string `json:"title"`
	Author []struct {
		Given  string `json:"given"`
		Family string `json:"family"`
	} `json:"author"`
	ContainerTitle []string `json:"container-title"`
	Publisher      string   `json:"publisher"`
	Type           string   `json:"type"`
	URL            string   `json:"URL"`
	Page           string   `json:"page"`
	Volume         string   `json:"volume"`
	Issue          string   `json:"issue"`
	Issued         struct {
		DateParts [][]int `json:"date-parts"`
	} `json:"issued"`
}

// formatIssued renders Crossref date-parts ([[2024,3,5]]) as a date string.
func formatIssued(parts [][]int) string {
	if len(parts) == 0 || len(parts[0]) == 0 {
		return ""
	}
	d := parts[0]
	s := fmt.Sprintf("%04d", d[0])
	if len(d) > 1 && d[1] > 0 {
		s += fmt.Sprintf("-%02d", d[1])
		if len(d) > 2 && d[2] > 0 {
			s += fmt.Sprintf("-%02d", d[2])
		}
	}
	return s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		return
	}
}

func withLogging(next http.Handler, logf func(string, ...any)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if logf != nil {
			logf("%s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}
