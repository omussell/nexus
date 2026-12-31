// Command vulcanus ingests the NDJSON files the nauvis and fulgora systems
// wrote out into a DuckDB database, into separate tables (Nauvis into a single
// `nauvis` table, each Fulgora source into its own table). After ingestion it
// can optionally run ROR matching against the nauvis records, retraction
// matching between nauvis and retractionwatch records, member matching between
// nauvis records and the member_info roster, or citation matching of nauvis
// reference lists against the nauvis corpus.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/nexus/vulcanus/internal/fulgora"
	"github.com/nexus/vulcanus/internal/ingest"
	"github.com/nexus/vulcanus/internal/nauvis"
)

func main() {
	only := flag.String("only", "all", "which provider to ingest: nauvis, fulgora, or all (use 'match' to only run matching)")
	nauvisDB :=
		flag.String("nauvis-db", "nauvis.db", "path to the nauvis SQLite database")
	nauvisPath := flag.String("nauvis-dir", "", "path to the nauvis system directory (data root)")
	fulgoraDB :=
		flag.String("fulgora-db", "fulgora.db", "path to the fulgora SQLite database")
	fulgoraPath :=
		flag.String("fulgora-dir", "", "path to the fulgora data root (output dir)")
	outDB :=
		flag.String("duckdb", "vulcanus.duckdb", "path to the DuckDB database to write")
	matchROR := flag.Bool("match-ror", false, "run ROR matching against nauvis records after ingestion")
	matchRetractions := flag.Bool("match-retractions", false, "run retraction matching against nauvis records after ingestion")
	matchMembers := flag.Bool("match-members", false, "run member matching (nauvis member ids against the member_info roster) after ingestion")
	matchCitations := flag.Bool("match-citations", false, "run citation matching against nauvis records after ingestion")
	useParquet := flag.Bool("parquet", false, "read parquet files instead of JSON")
	flag.Parse()

	// Create a logger that writes to stderr.
	lg := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if *only != "nauvis" && *only != "fulgora" && *only != "all" && *only != "match" {
		log.Fatalf("vulcanus: -only must be nauvis, fulgora, all, or match (got %q)", *only)
	}
	if *only == "nauvis" && *nauvisPath == "" {
		log.Fatal("vulcanus: -nauvis-dir is required to ingest nauvis data")
	}
	if *only == "fulgora" && *fulgoraPath == "" {
		log.Fatal("vulcanus: -fulgora-dir is required to ingest fulgora data")
	}
	if *only == "all" && (*nauvisPath == "" || *fulgoraPath == "") {
		log.Fatal("vulcanus: both -nauvis-dir and -fulgora-dir are required when -only=all")
	}

	ctx := context.Background()

	if doNauvis(*only) {
		n, err := runNauvis(ctx, *nauvisDB, *nauvisPath, *outDB, *useParquet, lg)
		if err != nil {
			log.Fatalf("vulcanus: nauvis ingest: %v", err)
		}
		fmt.Printf("vulcanus: ingested %d nauvis records into %s\n", n, filepath.Clean(*outDB))
	}

	if doFulgora(*only) {
		n, err := runFulgora(ctx, *fulgoraDB, *fulgoraPath, *outDB, *useParquet, lg)
		if err != nil {
			log.Fatalf("vulcanus: fulgora ingest: %v", err)
		}
		fmt.Printf("vulcanus: ingested %d fulgora records into %s\n", n, filepath.Clean(*outDB))
	}

	// Optionally run ROR matching if requested.
	if *matchROR {
		if err := ingest.RunRORMatches(ctx, *outDB); err != nil {
			log.Fatalf("vulcanus: ROR matching: %v", err)
		}
		fmt.Printf("vulcanus: ROR matching complete\n")
	}

	// Optionally run retraction matching if requested.
	if *matchRetractions {
		if err := ingest.RunRetractionMatches(ctx, *outDB); err != nil {
			log.Fatalf("vulcanus: retraction matching: %v", err)
		}
		fmt.Printf("vulcanus: retraction matching complete\n")
	}

	// Optionally run member matching if requested.
	if *matchMembers {
		if err := ingest.RunMemberMatches(ctx, *outDB); err != nil {
			log.Fatalf("vulcanus: member matching: %v", err)
		}
		fmt.Printf("vulcanus: member matching complete\n")
	}

	// Optionally run citation matching if requested.
	if *matchCitations {
		if err := ingest.RunCitationMatches(ctx, *outDB); err != nil {
			log.Fatalf("vulcanus: citation matching: %v", err)
		}
		fmt.Printf("vulcanus: citation matching complete\n")
	}
}

// doNauvis reports whether the selected provider includes Nauvis.
func doNauvis(only string) bool {
	return only == "nauvis" || only == "all"
}

// doFulgora reports whether the selected provider includes Fulgora.
func doFulgora(only string) bool {
	return only == "fulgora" || only == "all"
}

// runNauvis opens the Nauvis store and ingests it into outDB, returning the
// number of records loaded.
func runNauvis(ctx context.Context, dbPath, outDir, outDB string, useParquet bool, lg *slog.Logger) (int, error) {
	vis, err := nauvis.Open(dbPath)
	if err != nil {
		return 0, fmt.Errorf("open nauvis store: %w", err)
	}
	defer vis.Close()
	return ingest.Run(ctx, vis, outDir, outDB, useParquet, lg)
}

// runFulgora opens the Fulgora store and ingests it into outDB, returning the
// number of records loaded.
func runFulgora(ctx context.Context, dbPath, outDir, outDB string, useParquet bool, lg *slog.Logger) (int, error) {
	store, err := fulgora.Open(dbPath, outDir)
	if err != nil {
		return 0, fmt.Errorf("open fulgora store: %w", err)
	}
	defer store.Close()
	return ingest.Run(ctx, store, outDir, outDB, useParquet, lg)
}
