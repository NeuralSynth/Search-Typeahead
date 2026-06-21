package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"typeahead/internal/bootstrap"
	"typeahead/internal/buffer"
	"typeahead/internal/config"
	"typeahead/internal/handlers"
	"typeahead/internal/middleware"
	"typeahead/internal/suggest"
)

func main() {
	cfg := config.Load()

	r := bootstrap.InitializeRing(cfg)
	c := bootstrap.InitializeCache(cfg, r)
	ranker := bootstrap.InitializeRanker(cfg)

	suggester := suggest.NewSuggester(c)
	flusher := buffer.NewBatchFlusher(c, ranker)
	batch := buffer.NewBatchBuffer(flusher, cfg.BatchFlushSize, cfg.BatchFlushInterval)
	batch.Start()

	mux := http.NewServeMux()
	mux.Handle("/suggest", handlers.NewSuggestHandler(suggester))
	mux.Handle("/search", handlers.NewSearchHandler(batch))
	mux.Handle("/debug", handlers.NewDebugHandler(r, c))
	mux.Handle("/", http.FileServer(http.Dir("static")))

	srv := &http.Server{
		Addr:    cfg.ServerADDR,
		Handler: middleware.Timeout(cfg.RequestTimeout)(mux),
	}

	go func() {
		log.Printf("server listening on %s", cfg.ServerADDR)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	log.Println("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), cfg.BatchFlushInterval+5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("server shutdown error: %v", err)
	}
	batch.Stop()
	log.Println("shutdown complete")
}
