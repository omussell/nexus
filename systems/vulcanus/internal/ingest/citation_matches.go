package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nexus/vulcanus/internal/citations"
)

// RunCitationMatches matches the reference lists of the nauvis records
// stored in the DuckDB at dbPath against the paper corpus in the same
// database, writing citation edges to the citation_matches table. It is a
// no-op if the nauvis table does not yet exist.
//
// References carrying a DOI are exact edges when the target DOI is in the
// corpus; the rest are matched by title (see the citations package).
func RunCitationMatches(ctx context.Context, dbPath string) error {
	readDB, err := openDuckDB(dbPath)
	if err != nil {
		return fmt.Errorf("open DuckDB: %w", err)
	}
	defer readDB.Close()

	if !hasTable(ctx, readDB, "nauvis") {
		return nil
	}

	papers, err := queryCorpus(ctx, readDB)
	if err != nil {
		return fmt.Errorf("query corpus: %w", err)
	}
	records, err := queryReferenceRecords(ctx, readDB)
	if err != nil {
		return fmt.Errorf("query references: %w", err)
	}

	ix := citations.NewIndex(papers)
	fmt.Printf("vulcanus: citation matching: %d papers indexed, %d records with references\n",
		ix.Papers(), len(records))

	edges, err := matchReferences(ix, records)
	if err != nil {
		return err
	}

	var doiEdges, titleEdges int
	for _, e := range edges {
		if e.Method == citations.MethodDOI {
			doiEdges++
		} else {
			titleEdges++
		}
	}
	fmt.Printf("vulcanus: citation matching: %d edges (%d by DOI, %d by title)\n",
		len(edges), doiEdges, titleEdges)

	writeDB, err := openDuckDB(dbPath)
	if err != nil {
		return fmt.Errorf("open write DuckDB: %w", err)
	}
	defer writeDB.Close()

	tx, err := writeDB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := resetCitationMatchesTable(ctx, tx); err != nil {
		return err
	}

	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO citation_matches (citing_doi, cited_doi, reference, method, confidence) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare citation insert: %w", err)
	}
	defer stmt.Close()

	for _, e := range edges {
		if _, err := stmt.ExecContext(ctx, e.CitingDOI, e.CitedDOI, e.Reference, e.Method, e.Confidence); err != nil {
			return fmt.Errorf("insert citation match: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// citationEdge is one row of the citation_matches table.
type citationEdge struct {
	CitingDOI  string
	CitedDOI   string
	Reference  string
	Method     string
	Confidence float64
}

// referenceRecord is one nauvis record's DOI and its parsed reference list.
type referenceRecord struct {
	DOI  string
	Refs []citations.Reference
}

// queryCorpus extracts the matchable fields of every nauvis record: DOI,
// title, publication year, and first author family name.
func queryCorpus(ctx context.Context, db *sql.DB) ([]citations.Paper, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT
			doi,
			json_extract_string(record, '$.title[0]'),
			TRY_CAST(json_extract_string(record, '$.issued.date-parts[0][0]') AS INTEGER),
			json_extract_string(record, '$.author[0].family')
		FROM nauvis
		WHERE doi IS NOT NULL AND doi != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var papers []citations.Paper
	for rows.Next() {
		var p citations.Paper
		var title, author sql.NullString
		var year sql.NullInt64
		if err := rows.Scan(&p.DOI, &title, &year, &author); err != nil {
			return nil, err
		}
		p.Title = title.String
		p.Author = author.String
		if year.Valid {
			p.Year = int(year.Int64)
		}
		papers = append(papers, p)
	}
	return papers, rows.Err()
}

// rawReference mirrors the Crossref reference object fields the matcher uses.
type rawReference struct {
	DOI          string `json:"DOI"`
	Unstructured string `json:"unstructured"`
	ArticleTitle string `json:"article-title"`
	Year         string `json:"year"`
	Author       string `json:"author"`
}

// queryReferenceRecords returns the DOI and parsed reference list of every
// nauvis record that carries references.
func queryReferenceRecords(ctx context.Context, db *sql.DB) ([]referenceRecord, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT doi, CAST(json_extract(record, '$.reference') AS VARCHAR)
		FROM nauvis
		WHERE doi IS NOT NULL AND doi != ''
		  AND json_extract(record, '$.reference') IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []referenceRecord
	for rows.Next() {
		var rec referenceRecord
		var raw string
		if err := rows.Scan(&rec.DOI, &raw); err != nil {
			return nil, err
		}
		var refs []rawReference
		if err := json.Unmarshal([]byte(raw), &refs); err != nil {
			return nil, fmt.Errorf("parse references of %s: %w", rec.DOI, err)
		}
		for _, r := range refs {
			text := r.Unstructured
			if text == "" {
				text = r.ArticleTitle
			}
			if strings.TrimSpace(text) == "" && r.DOI == "" {
				continue
			}
			ref := citations.Reference{
				DOI:  strings.ToLower(strings.TrimSpace(r.DOI)),
				Text: text,
				Year: citations.YearIn(r.Year),
			}
			if a := strings.TrimSpace(r.Author); a != "" {
				ref.Author = strings.Fields(a)[0]
			}
			rec.Refs = append(rec.Refs, ref)
		}
		if len(rec.Refs) > 0 {
			records = append(records, rec)
		}
	}
	return records, rows.Err()
}

// matchReferences runs the matcher over every record's references in
// parallel, returning one edge per matched reference.
func matchReferences(ix *citations.Index, records []referenceRecord) ([]citationEdge, error) {
	numWorkers := runtime.GOMAXPROCS(0)
	if numWorkers > 8 {
		numWorkers = 8
	}

	type job struct {
		citing string
		refs   []citations.Reference
	}
	jobs := make(chan job, len(records))
	for _, rec := range records {
		jobs <- job{rec.DOI, rec.Refs}
	}
	close(jobs)

	var mu sync.Mutex
	var edges []citationEdge

	var refsProcessed int64
	var refsTotal int64
	for _, rec := range records {
		refsTotal += int64(len(rec.Refs))
	}

	start := time.Now()
	reportTicker := time.NewTicker(5 * time.Second)
	defer reportTicker.Stop()

	var wg sync.WaitGroup
	for w := 0; w < numWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			local := make([]citationEdge, 0, 64)
			for j := range jobs {
				for i := range j.refs {
					m := ix.MatchReference(j.refs[i])
					atomic.AddInt64(&refsProcessed, 1)
					if m != nil {
						local = append(local, citationEdge{
							CitingDOI:  j.citing,
							CitedDOI:   m.CitedDOI,
							Reference:  m.Reference,
							Method:     m.Method,
							Confidence: m.Confidence,
						})
					}
				}
			}
			mu.Lock()
			edges = append(edges, local...)
			mu.Unlock()
		}()
	}

	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-reportTicker.C:
				p := atomic.LoadInt64(&refsProcessed)
				elapsed := time.Since(start)
				rate := 0.0
				if elapsed.Seconds() > 0 {
					rate = float64(p) / elapsed.Seconds()
				}
				fmt.Printf("vulcanus: citation matching: %d/%d refs (%.0f refs/sec)\n", p, refsTotal, rate)
			case <-stop:
				return
			}
		}
	}()

	wg.Wait()
	close(stop)
	return edges, nil
}

// resetCitationMatchesTable creates (or replaces) the citation_matches table.
func resetCitationMatchesTable(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS citation_matches`); err != nil {
		return fmt.Errorf("drop citation_matches: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE citation_matches (
		citing_doi  TEXT,
		cited_doi   TEXT,
		reference   TEXT,
		method      TEXT,
		confidence  DOUBLE
	)`); err != nil {
		return fmt.Errorf("create citation_matches: %w", err)
	}
	return nil
}
