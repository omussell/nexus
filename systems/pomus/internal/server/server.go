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
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/nexus/pid/pid"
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
	CroidURL  string // identifier resolution (identifier -> CROID)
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
	tmpls, err := template.New("").Funcs(template.FuncMap{
		// comma renders a count with thousands separators, the way the
		// Crossref participation report formats its numbers.
		"comma": commaInt,
		// sourceName renders a fulgora source key as a display name; keys
		// without a mapping render as stored.
		"sourceName": func(s string) string {
			switch s {
			case "ror":
				return "ROR"
			case "retractionwatch":
				return "Retraction Watch"
			case "member_info":
				return "Crossref members"
			}
			return s
		},
	}).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	return &Server{
		up:     NewUpstreams(cfg.AquiloURL, cfg.GlebaURL, cfg.NexusURL, cfg.CroidURL),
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
//	GET /lookup          -> resolve an identifier (?type=doi|ror|member|
//	                       retraction, ?id=) to its CROID and redirect there
//	GET /members         -> the participation member search (?q=, ?limit=)
//	GET /members/{id}    -> one member's participation report
//	GET /static/{file}   -> embedded styles and scripts
//	GET /healthz         -> liveness probe
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleHome)
	mux.HandleFunc("GET /croid", s.handleCroidRedirect)
	mux.HandleFunc("GET /croid/{croid}", s.handleCroid)
	mux.HandleFunc("GET /lookup", s.handleLookup)
	mux.HandleFunc("GET /members", s.handleMembers)
	mux.HandleFunc("GET /members/{id}", s.handleMember)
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
	Edges    []Relationship
	Showing  string
	Page     int
	PrevPage int
	NextPage int
	LastPage int
	HasFirst bool
	HasPrev  bool
	HasNext  bool
	HasLast  bool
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
	{Kind: "Entity", Label: "Emerald (member)", Croid: "FWr7wRaALiGLEVa-NNkA42UXijRNvlSf", Note: "deposits · member roster"},
	{Kind: "Dataset", Label: "ROR 2.17", Croid: "YjK-YbgGERAeAntNFzsMz-Qw56BJfVeG", Note: "evidence source · is-funded-by"},
	{Kind: "Dataset", Label: "Retraction Watch 2026-12-30", Croid: "uSDOh1Y7jYq5tgGC-aJSy0_xNG7k1SzB", Note: "evidence source · is-retracted-by"},
}

type homeView struct {
	Examples       []homeExample
	ExampleArticle homeExample // the first article example, for the search hint
	Lookups        []lookupOption
	LookupErr      string // "notfound" or "error" when the last lookup failed
	LookupID       string // the identifier the failed lookup was for
	LookupLabel    string // the display label of that identifier type
}

// lookupOption is one identifier form the home page offers next to its input:
// the ?type= key handleLookup resolves, the display label, and the input
// placeholder.
type lookupOption struct {
	Key         string
	Label       string
	Placeholder string
}

// lookupOptions are the identifier types the home page lists, in display
// order. Every one resolves to a CROID minted by croid.
var lookupOptions = []lookupOption{
	{Key: "doi", Label: "DOI", Placeholder: "e.g. 10.1021/acsanm.4c02176"},
	{Key: "ror", Label: "ROR ID", Placeholder: "e.g. 01h0zpd94"},
	{Key: "member", Label: "Member ID", Placeholder: "e.g. 140"},
	{Key: "retraction", Label: "Retraction DOI", Placeholder: "e.g. 10.1105/tpc.15.00595"},
}

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	view := homeView{Examples: homeExamples, Lookups: lookupOptions}
	for _, e := range homeExamples {
		if e.Kind == "Article" {
			view.ExampleArticle = e
			break
		}
	}
	// A failed lookup redirects back here with ?lookup_err=, ?lookup_type=
	// and ?lookup_id=; render the notice for it.
	q := r.URL.Query()
	view.LookupErr = q.Get("lookup_err")
	view.LookupID = q.Get("lookup_id")
	for _, o := range lookupOptions {
		if o.Key == q.Get("lookup_type") {
			view.LookupLabel = o.Label
		}
	}
	s.render(w, http.StatusOK, "home", view)
}

// handleLookup resolves a known identifier to its CROID and redirects to the
// entity's page. ?type= selects the identifier family — doi, ror, member,
// retraction — and ?id= its value; croid mints every identity, so all four
// resolve through it. DOIs are normalised (resolver URLs stripped, lower-
// cased) and ROR IDs expanded to the full URL fulgora minted entity CROIDs
// for; the pid package does both. An unknown or unparsable identifier
// redirects back to the home page with a notice.
func (s *Server) handleLookup(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	typ, id := q.Get("type"), strings.TrimSpace(q.Get("id"))
	if id == "" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	fail := func(kind string) {
		http.Redirect(w, r, "/?lookup_err="+url.QueryEscape(kind)+
			"&lookup_type="+url.QueryEscape(typ)+
			"&lookup_id="+url.QueryEscape(id), http.StatusFound)
	}

	var (
		croid string
		err   error
	)
	switch typ {
	case "doi":
		doi, nerr := pid.NormalizeURL(id)
		if nerr != nil {
			fail("notfound")
			return
		}
		croid, err = s.up.IdentityCroid(r.Context(), "DOI", "nauvis", doi)
	case "ror":
		rorURL, nerr := pid.NormalizeRORURL(id)
		if nerr != nil {
			fail("notfound")
			return
		}
		croid, err = s.up.IdentityCroid(r.Context(), "ror", "fulgora", rorURL)
	case "member":
		croid, err = s.up.IdentityCroid(r.Context(), "member_info", "fulgora", id)
	case "retraction":
		doi, nerr := pid.NormalizeURL(id)
		if nerr != nil {
			fail("notfound")
			return
		}
		croid, err = s.up.IdentityCroid(r.Context(), "retractionwatch", "fulgora", doi)
	default:
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	if errors.Is(err, ErrNotFound) {
		fail("notfound")
		return
	}
	if err != nil {
		fail("error")
		return
	}
	http.Redirect(w, r, "/croid/"+url.PathEscape(croid), http.StatusFound)
}

// -- participation pages ------------------------------------------------------

// membersView is the participation member search page: the query as typed
// and the hits gleba returned.
type membersView struct {
	Query string
	Hits  section[[]MemberHit]
}

// memberPageView is one member's participation report page, formatted like
// the Crossref participation report: the member name, the total registered
// records of the selected period, period and work-type filters, and one
// card per relevant key metadata element showing a single percentage.
type memberPageView struct {
	ID       int64
	Croid    string // the entity CROID nexus resolved for the member, when known
	Name     string
	Meta     string
	Notice   string
	Err      string
	Missing  bool
	Period   string
	Total    int64
	Periods  []memberPeriodOpt
	Types    []memberTypeOpt
	Type     string
	Elements []memberElement
	NoData   bool
	Years    []MemberYearCount
}

// memberPeriodOpt is one date-filter option with its record count.
type memberPeriodOpt struct {
	Key   string
	Label string
	Count int64
}

// memberTypeOpt is one work-type chip: the gleba type, its display label
// and its record count in the selected period.
type memberTypeOpt struct {
	Type    string
	Label   string
	Records int64
}

// memberElement is one coverage card: the element's display label and its
// single percentage score.
type memberElement struct {
	Label   string
	Percent int
}

// memberPeriods are the participation periods as date-filter options, in
// filter order. gleba classifies records into current (the current year
// and up to two years previously) and backfile (everything older), in
// addition to the all-records total.
var memberPeriods = []struct{ key, label string }{
	{"all", "All time"},
	{"current", "Current records"},
	{"backfile", "Back records"},
}

// coverageElements are the key metadata elements in report order; the page
// shows them this way.
var coverageElements = []string{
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

// elementLabels are the display labels of the key metadata elements — the
// ones the Crossref participation report uses.
var elementLabels = map[string]string{
	"references":          "References",
	"abstracts":           "Abstracts",
	"orcids":              "ORCID iDs",
	"affiliations":        "Affiliations",
	"ror-ids":             "ROR IDs",
	"funders":             "Funder Registry IDs",
	"award-numbers":       "Funding award numbers",
	"update-policies":     "Crossmark enabled",
	"resource-links":      "Text-mining URLs",
	"licenses":            "License URLs",
	"similarity-checking": "Similarity Check URLs",
}

// typeLabels are the display labels of the work types — the ones the
// Crossref participation report uses for its content-type chips.
var typeLabels = map[string]string{
	"book":                "Books",
	"book-chapter":        "Book Chapters",
	"book-part":           "Book Parts",
	"book-section":        "Book Sections",
	"book-set":            "Book Sets",
	"book-track":          "Book Tracks",
	"component":           "Components",
	"database":            "Databases",
	"dataset":             "Datasets",
	"dissertation":        "Dissertations",
	"edited-book":         "Edited Books",
	"grant":               "Grants",
	"journal-article":     "Journal Articles",
	"monograph":           "Monographs",
	"other":               "Others",
	"peer-review":         "Peer Reviews",
	"posted-content":      "Preprints",
	"proceedings-article": "Conference Papers",
	"reference-book":      "Reference Books",
	"reference-entry":     "Reference Entries",
	"report":              "Reports",
	"report-component":    "Report Components",
	"standard":            "Standards",
}

// typeLabel returns the display label of a work type: the Crossref label
// when known, else the type humanized ("journal-issue" → "Journal Issue").
func typeLabel(typ string) string {
	if l, ok := typeLabels[typ]; ok {
		return l
	}
	words := strings.Split(typ, "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// elementRelevance maps each work type to the key metadata elements the
// Crossref participation report scores for it — the upstream
// CONTENT_TYPE_COVERAGE_FIELDS mapping, in gleba element names. A type not
// listed is scored on all 11 elements.
var (
	identityElements = []string{"affiliations", "orcids", "ror-ids"}
	standardElements = []string{"abstracts", "affiliations", "licenses", "orcids", "references", "ror-ids", "similarity-checking", "resource-links"}
	fundingElements  = []string{"abstracts", "affiliations", "award-numbers", "funders", "licenses", "orcids", "references", "ror-ids", "similarity-checking", "resource-links"}
)

var elementRelevance = map[string][]string{
	"book":                coverageElements,
	"book-chapter":        coverageElements,
	"edited-book":         coverageElements,
	"journal-article":     coverageElements,
	"monograph":           coverageElements,
	"proceedings-article": coverageElements,
	"reference-book":      coverageElements,
	"report":              coverageElements,
	"dissertation":        coverageElements,
	"book-part":           fundingElements,
	"book-section":        fundingElements,
	"other":               fundingElements,
	"posted-content":      fundingElements,
	"report-component":    fundingElements,
	"component":           standardElements,
	"reference-entry":     standardElements,
	"standard":            standardElements,
	"book-set":            identityElements,
	"peer-review":         identityElements,
	"book-track":          {"abstracts", "affiliations", "licenses", "orcids", "references", "ror-ids", "similarity-checking"},
	"database":            {"affiliations", "licenses", "orcids", "ror-ids"},
	"dataset":             {"affiliations", "award-numbers", "funders", "licenses", "orcids", "references", "ror-ids", "similarity-checking", "resource-links"},
	"grant":               {"affiliations", "award-numbers", "funders", "orcids", "ror-ids"},
}

// relevantElement reports whether an element is scored for a work type.
func relevantElement(typ, element string) bool {
	els, ok := elementRelevance[typ]
	if !ok {
		return true
	}
	for _, e := range els {
		if e == element {
			return true
		}
	}
	return false
}

// coveragePercent renders one element's coverage as a whole percentage the
// way the Crossref participation report does: rounded below 99, floored at
// or above it, so 99.6 never shows as 100.
func coveragePercent(present, total int64) int {
	if total <= 0 {
		return 0
	}
	p := float64(present) * 100 / float64(total)
	if p < 99 {
		return int(math.Round(p))
	}
	return int(math.Floor(p))
}

func (s *Server) handleMembers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}

	hits, err := s.up.SearchMembers(r.Context(), q, limit)
	var hitsSection section[[]MemberHit]
	if err != nil {
		msg, nf := classifyErr(err)
		hitsSection = section[[]MemberHit]{Err: msg, Missing: nf}
	} else {
		hitsSection = section[[]MemberHit]{Data: hits}
	}
	s.render(w, http.StatusOK, "members", membersView{Query: q, Hits: hitsSection})
}

func (s *Server) handleMember(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	page := memberPageView{ID: id}
	if err != nil {
		page.Notice = "member id must be a number"
		s.render(w, http.StatusOK, "member", page)
		return
	}

	rep, err := s.up.MemberReport(r.Context(), id)
	if err != nil {
		msg, nf := classifyErr(err)
		page.Err, page.Missing = msg, nf
		s.render(w, http.StatusOK, "member", page)
		return
	}

	q := r.URL.Query()
	period := q.Get("period")
	if !validPeriod(period) {
		period = memberPeriods[1].key // the upstream default: current records
	}
	page.Name = rep.Name
	// The entity CROID nexus resolved for this member, when nexus knows it.
	if croid, err := s.up.EntityCroid(r.Context(), "member_info", strconv.FormatInt(id, 10)); err == nil {
		page.Croid = croid
	}
	switch {
	case rep.Location != "" && len(rep.Prefixes) > 0:
		page.Meta = rep.Location + " · DOI prefixes " + strings.Join(rep.Prefixes, ", ")
	case rep.Location != "":
		page.Meta = rep.Location
	case len(rep.Prefixes) > 0:
		page.Meta = "DOI prefixes " + strings.Join(rep.Prefixes, ", ")
	}
	page.Years = rep.Years
	page.Period = period
	page.Total = rep.Counts[period]
	for _, p := range memberPeriods {
		page.Periods = append(page.Periods, memberPeriodOpt{Key: p.key, Label: p.label, Count: rep.Counts[p.key]})
	}

	// The work-type chips: the types with records in the selected period,
	// sorted by label like the upstream report.
	for _, t := range rep.Types[period] {
		if t.Records > 0 {
			page.Types = append(page.Types, memberTypeOpt{Type: t.Type, Label: typeLabel(t.Type), Records: t.Records})
		}
	}
	sort.Slice(page.Types, func(i, j int) bool { return page.Types[i].Label < page.Types[j].Label })

	// The selected type: the one asked for when it has records in the
	// period, else the type with the most records (ties keep the first).
	page.Type = q.Get("type")
	if !hasType(page.Types, page.Type) {
		page.Type = ""
		for _, t := range page.Types {
			if page.Type == "" || t.Records > typeRecords(page.Types, page.Type) {
				page.Type = t.Type
			}
		}
	}

	// One card per element relevant to the selected type, in report order;
	// an element with no score renders as 0%, the way the upstream report
	// treats absent coverage.
	if page.Type != "" {
		scores := map[string]MemberCoverageScore{}
		for _, sc := range rep.Coverage[period][page.Type] {
			scores[sc.Element] = sc
		}
		for _, e := range coverageElements {
			if !relevantElement(page.Type, e) {
				continue
			}
			sc := scores[e]
			page.Elements = append(page.Elements, memberElement{
				Label:   elementLabels[e],
				Percent: coveragePercent(sc.Present, sc.Total),
			})
		}
	}
	page.NoData = len(page.Elements) == 0

	s.render(w, http.StatusOK, "member", page)
}

// validPeriod reports whether p is one of the participation periods.
func validPeriod(p string) bool {
	for _, e := range memberPeriods {
		if e.key == p {
			return true
		}
	}
	return false
}

// hasType reports whether typ is one of the work types.
func hasType(types []memberTypeOpt, typ string) bool {
	for _, t := range types {
		if t.Type == typ {
			return true
		}
	}
	return false
}

// typeRecords returns the record count of one work type.
func typeRecords(types []memberTypeOpt, typ string) int64 {
	for _, t := range types {
		if t.Type == typ {
			return t.Records
		}
	}
	return 0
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

	// ?page= selects the relationships page (1-based); anything unparsable
	// falls back to the first page.
	page := 1
	if v := r.URL.Query().Get("page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 1 {
			page = n
		}
	}

	// An HTMX request swaps the relationships table alone: answer with just
	// the partial so the page never reloads and the scroll position holds.
	if r.Header.Get("HX-Request") == "true" {
		rels, rTotal, rErr := s.up.Relationships(ctx, croid, relsPageSize, (page-1)*relsPageSize)
		s.render(w, http.StatusOK, "relationships", buildRels(rels, rTotal, page, rErr))
		return
	}

	var (
		wg     sync.WaitGroup
		art    *Article
		aErr   error
		ds     *Dataset
		ent    *Entity
		st     *Stats
		sErr   error
		rels   []Relationship
		rTotal int
		rErr   error
	)
	wg.Add(5)
	go func() { defer wg.Done(); art, aErr = s.up.Article(ctx, croid) }()
	go func() { defer wg.Done(); ds, _ = s.up.Dataset(ctx, croid) }()
	go func() { defer wg.Done(); ent, _ = s.up.Entity(ctx, croid) }()
	go func() { defer wg.Done(); st, sErr = s.up.Stats(ctx, croid) }()
	go func() {
		defer wg.Done()
		rels, rTotal, rErr = s.up.Relationships(ctx, croid, relsPageSize, (page-1)*relsPageSize)
	}()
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
			Rels:  buildRels(rels, rTotal, page, rErr),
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
			Rels: buildRels(rels, rTotal, page, rErr),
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
			Rels: buildRels(rels, rTotal, page, rErr),
		})
		return
	}
	s.render(w, http.StatusOK, "croid", croidView{
		Croid: croid,
		Meta:  buildMeta(nil, aErr),
		Stats: buildStats(st, sErr),
		Rels:  buildRels(rels, rTotal, page, rErr),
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

// relsPageSize is how many relationship edges one page of the table shows.
// A member's deposits edges can number in the thousands, so the table is
// paginated rather than listing every edge at once.
const relsPageSize = 20

// commaInt renders a count with thousands separators.
func commaInt(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func buildRels(rels []Relationship, total, page int, err error) section[relsView] {
	if err != nil {
		msg, nf := classifyErr(err)
		return section[relsView]{Err: msg, Missing: nf}
	}
	view := relsView{Edges: rels, Page: page, PrevPage: page - 1, NextPage: page + 1}
	if total > 0 {
		from := (page-1)*relsPageSize + 1
		to := page * relsPageSize
		if to > total {
			to = total
		}
		view.Showing = fmt.Sprintf("Showing %d–%d of %s.", from, to, commaInt(int64(total)))
		view.LastPage = (total + relsPageSize - 1) / relsPageSize
	}
	view.HasFirst = page > 1
	view.HasPrev = page > 1
	view.HasNext = page*relsPageSize < total
	view.HasLast = page < view.LastPage
	return section[relsView]{Data: view}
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
