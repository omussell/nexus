// Command pomus serves the frontend for the nexus pipeline: server-rendered,
// HTML-first pages that present the data owned by the other systems — article
// metadata from aquilo, citation statistics and member participation reports
// from gleba, relationships from nexus, fulgora dataset records via aquilo,
// and identifier resolution from croid. The upstreams are read over HTTP at
// request time; each section degrades on its own when a service is
// unreachable.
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

	"github.com/nexus/pomus/internal/server"
)

const defaultAddr = ":8092"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	addr := flag.String("addr", envOr("POMUS_ADDR", defaultAddr), "listen address (host:port)")
	aquiloURL := flag.String("aquilo", envOr("POMUS_AQUILO_URL", "http://localhost:8080"), "aquilo base URL (article metadata)")
	glebaURL := flag.String("gleba", envOr("POMUS_GLEBA_URL", "http://localhost:8091"), "gleba base URL (citation statistics)")
	nexusURL := flag.String("nexus", envOr("POMUS_NEXUS_URL", "http://localhost:8080"), "nexus base URL (relationships)")
	croidURL := flag.String("croid", envOr("POMUS_CROID_URL", "http://localhost:9090"), "croid base URL (identifier resolution)")
	flag.Parse()

	lg := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := serve(ctx, *addr, server.Config{
		AquiloURL: *aquiloURL,
		GlebaURL:  *glebaURL,
		NexusURL:  *nexusURL,
		CroidURL:  *croidURL,
	}, lg); err != nil {
		log.Fatalf("pomus: %v", err)
	}
}

// serve runs the HTTP service until ctx is cancelled.
func serve(ctx context.Context, addr string, cfg server.Config, lg *slog.Logger) error {
	srv, err := server.New(cfg, func(format string, args ...any) {
		lg.Info(fmt.Sprintf(format, args...))
	})
	if err != nil {
		return err
	}

	lg.Info("listening", "addr", addr)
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
