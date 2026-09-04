// Package metrics publishes server counters over HTTP.
//
// It is expvar, not Prometheus: the roadmap asks for counters, and this module
// has four direct dependencies. Anything richer can scrape /debug/vars.
//
// The endpoint is unauthenticated and exposes queue depths and tick timings, so
// it belongs on loopback. config defaults it there.
package metrics

import (
	"context"
	"expvar"
	"log/slog"
	"net/http"
	"time"
)

// Publish registers a named metric source. The function is called on the
// scraping request's goroutine, so it must only read values that are safe to
// read from anywhere -- an atomic, or a channel length.
func Publish(name string, f func() any) {
	expvar.Publish(name, expvar.Func(f))
}

// Serve runs the metrics listener until ctx is cancelled.
//
// A bind failure is logged and swallowed rather than fatal: losing observability
// is not a reason to refuse to run a game server.
func Serve(ctx context.Context, addr string) {
	if addr == "" {
		slog.Info("metrics endpoint disabled")
		return
	}

	mux := http.NewServeMux()
	mux.Handle("/debug/vars", expvar.Handler())
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	slog.Info("metrics listening", "addr", addr, "path", "/debug/vars")
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		slog.Warn("metrics endpoint unavailable", "addr", addr, "err", err)
	}
}
