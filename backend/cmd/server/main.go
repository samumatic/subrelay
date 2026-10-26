package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/samumatic/subrelay/backend/internal/httpapi"
	sqlitestore "github.com/samumatic/subrelay/backend/internal/store/sqlite"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	dataDir := os.Getenv("SUBRELAY_DATA_DIR")
	if dataDir == "" {
		dataDir = "data"
	}
	dbPath := filepath.Join(dataDir, "subrelay.sqlite")

	store, err := sqlitestore.New(dbPath)
	if err != nil {
		log.Fatalf("failed to initialize sqlite store: %v", err)
	}

	strictOutbound := false
	switch strings.ToLower(strings.TrimSpace(os.Getenv(httpapi.OutboundStrictEnv))) {
	case "1", "true", "yes", "on":
		strictOutbound = true
	}
	httpapi.ConfigureOutboundPolicy(strictOutbound)
	if strictOutbound {
		log.Printf("outbound connector requests: public addresses only (%s)", httpapi.OutboundStrictEnv)
	} else {
		log.Printf("outbound connector requests: local network allowed (set %s=true to restrict to public addresses)", httpapi.OutboundStrictEnv)
	}

	internalAPISecret := os.Getenv("SUBRELAY_INTERNAL_API_SECRET")
	if internalAPISecret == "" {
		internalAPISecret = os.Getenv("AUTH_SECRET")
	}

	apiServer, err := httpapi.NewServer(store, httpapi.Config{
		DataDir:           dataDir,
		InternalAPISecret: internalAPISecret,
	})
	if err != nil {
		log.Fatalf("failed to initialize http api server: %v", err)
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           apiServer.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, syscall.SIGINT, syscall.SIGTERM)

	schedulerCtx, stopScheduler := context.WithCancel(context.Background())
	defer stopScheduler()
	go apiServer.RunScheduler(schedulerCtx)

	go func() {
		log.Printf("subrelay api listening on :%s", port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-shutdown
	stopScheduler()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}
