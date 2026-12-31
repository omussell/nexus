// Command gleba computes statistics about the data the vulcanus system has
// loaded into its DuckDB database — citation counts per article, record
// volume per source, retractions, ROR match coverage, and member
// participation — and records them, with the fingerprint of the database they
// were computed from, in its SQLite registry. A statistic is stale when the
// database has changed since its last run. With -serve it runs the HTTP
// statistics service instead of computing.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nexus/gleba/internal/server"
	"github.com/nexus/gleba/internal/store"
	"github.com/nexus/gleba/internal/vulcanus"
)

// stats lists the statistic names -only accepts, besides "all".
var stats = []string{"citations", "volume", "retractions", "ror-match", "participation"}

const defaultAddr = ":8091"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	duckdbPath := flag.String("duckdb", "vulcanus.duckdb", "path to the vulcanus DuckDB database (read)")
	dbPath := flag.String("db", "gleba.db", "path to the gleba SQLite registry")
	only := flag.String("only", "all", "which statistics to compute: citations, volume, retractions, ror-match, participation, or all")
	check := flag.Bool("check", false, "report which statistics are stale without computing")
	serve := flag.Bool("serve", false, "run the HTTP statistics service instead of computing")
	addr := flag.String("addr", envOr("GLEBA_ADDR", defaultAddr), "listen address for -serve (host:port)")
	flag.Parse()

	lg := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if *serve {
		if err := serveMode(ctx, *dbPath, *addr, lg); err != nil {
			log.Fatalf("gleba: %v", err)
		}
		return
	}

	selected, err := selectStats(*only)
	if err != nil {
		log.Fatalf("gleba: %v", err)
	}

	src, err := vulcanus.Open(*duckdbPath)
	if err != nil {
		log.Fatalf("gleba: %v", err)
	}
	defer src.Close()

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("gleba: open registry: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		log.Fatalf("gleba: migrate registry: %v", err)
	}

	fingerprint, err := src.Fingerprint(ctx)
	if err != nil {
		log.Fatalf("gleba: fingerprint vulcanus database: %v", err)
	}

	if *check {
		checkStale(ctx, st, selected, fingerprint)
		return
	}

	for _, stat := range selected {
		if err := compute(ctx, src, st, stat, fingerprint, lg); err != nil {
			log.Fatalf("gleba: %s: %v", stat, err)
		}
	}
}

// serveMode runs the HTTP statistics service until ctx is cancelled.
func serveMode(ctx context.Context, dbPath, addr string, lg *slog.Logger) error {
	srv, err := server.New(ctx, dbPath, func(format string, args ...any) {
		lg.Info(fmt.Sprintf(format, args...))
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	lg.Info("listening", "addr", addr, "db", dbPath)
	hs := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		lg.Info("shutting down")
	case err := <-errCh:
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return hs.Shutdown(shutdownCtx)
}

// envOr returns the value of the environment variable key, or def when unset
// or empty.
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// selectStats resolves the -only flag value to the list of statistic names.
func selectStats(only string) ([]string, error) {
	if only == "all" {
		return stats, nil
	}
	for _, name := range stats {
		if name == only {
			return []string{only}, nil
		}
	}
	return nil, fmt.Errorf("-only must be one of citations, volume, retractions, ror-match, participation, all (got %q)", only)
}

// checkStale reports, for each selected statistic, whether it is stale
// against the current fingerprint.
func checkStale(ctx context.Context, st *store.Store, selected []string, fingerprint string) {
	for _, stat := range selected {
		stale, err := st.Stale(ctx, stat, fingerprint)
		if err != nil {
			log.Fatalf("gleba: %s: %v", stat, err)
		}
		if stale {
			fmt.Printf("gleba: %s: stale\n", stat)
			continue
		}
		r, err := st.LatestRun(ctx, stat)
		if err != nil {
			log.Fatalf("gleba: %s: %v", stat, err)
		}
		finished := "never"
		if r.FinishedAt.Valid {
			finished = r.FinishedAt.String
		}
		fmt.Printf("gleba: %s: fresh (run %d, finished %s)\n", stat, r.ID, finished)
	}
}

// compute runs one statistic: records a run, queries the vulcanus database,
// replaces the statistic's rows in the registry, and prints a summary.
func compute(ctx context.Context, src *vulcanus.Store, st *store.Store, stat, fingerprint string, lg *slog.Logger) error {
	runID, err := st.BeginRun(ctx, stat, fingerprint)
	if err != nil {
		return fmt.Errorf("begin run: %w", err)
	}

	switch stat {
	case "citations":
		cs, ok, err := src.Citations(ctx)
		if err != nil {
			return err
		}
		if !ok {
			fmt.Printf("gleba: citations: skipped, vulcanus has no citation_matches table (run vulcanus with -match-citations)\n")
			return nil
		}
		if err := st.ReplaceCitations(ctx, runID, cs); err != nil {
			return err
		}
		var total int64
		for _, c := range cs {
			total += c.CitedBy
		}
		fmt.Printf("gleba: citations: %d articles, %d total citations\n", len(cs), total)
		if err := st.FinishRun(ctx, runID, int64(len(cs))); err != nil {
			return err
		}

	case "volume":
		vs, err := src.Volume(ctx)
		if err != nil {
			return err
		}
		if err := st.ReplaceSourceVolume(ctx, runID, vs); err != nil {
			return err
		}
		var total int64
		for _, v := range vs {
			total += v.Records
		}
		fmt.Printf("gleba: volume: %d sources, %d records\n", len(vs), total)
		if err := st.FinishRun(ctx, runID, int64(len(vs))); err != nil {
			return err
		}

	case "retractions":
		rs, ok, err := src.RetractionStats(ctx)
		if err != nil {
			return err
		}
		if !ok {
			fmt.Printf("gleba: retractions: skipped, vulcanus has no retractions view (run vulcanus with -match-retractions)\n")
			return nil
		}
		if err := st.ReplaceRetractions(ctx, runID, rs); err != nil {
			return err
		}
		fmt.Printf("gleba: retractions: %d papers retracted, %d notices\n", rs.Papers, rs.Notices)
		if err := st.FinishRun(ctx, runID, 1); err != nil {
			return err
		}

	case "ror-match":
		ms, err := src.RORMatchStats(ctx)
		if err != nil {
			return err
		}
		if len(ms) == 0 {
			fmt.Printf("gleba: ror-match: skipped, vulcanus has no ROR match tables (run vulcanus with -match-ror)\n")
			return nil
		}
		if err := st.ReplaceRORMatches(ctx, runID, ms); err != nil {
			return err
		}
		for _, m := range ms {
			fmt.Printf("gleba: ror-match: %s: %d matches over %d items, avg confidence %.3f\n",
				m.Kind, m.Matches, m.Items, m.AvgConfidence)
		}
		if err := st.FinishRun(ctx, runID, int64(len(ms))); err != nil {
			return err
		}

	case "participation":
		// Refresh the member roster from the vulcanus member_info data so
		// reports can name members; when the roster has not been ingested the
		// cached names stay in use.
		roster, ok, err := src.Members(ctx)
		if err != nil {
			return err
		}
		if ok {
			if err := st.ReplaceMembers(ctx, roster); err != nil {
				return err
			}
		} else {
			lg.Warn("vulcanus has no member_info table, keeping cached member names")
		}
		recs, err := src.Participation(ctx)
		if err != nil {
			return err
		}
		if err := st.ReplaceParticipation(ctx, runID, recs, time.Now().UTC().Year()); err != nil {
			return err
		}
		membersSeen := map[int64]struct{}{}
		for _, r := range recs {
			membersSeen[r.Member] = struct{}{}
		}
		fmt.Printf("gleba: participation: %d members, %d records\n", len(membersSeen), len(recs))
		if err := st.FinishRun(ctx, runID, int64(len(recs))); err != nil {
			return err
		}
	}

	lg.Info("computed statistic", "stat", stat, "run", runID, "fingerprint", fingerprint)
	return nil
}
