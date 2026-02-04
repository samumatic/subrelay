package main

import (
  "context"
  "log"
  "net/http"
  "os"
  "os/signal"
  "syscall"
  "time"

  "github.com/samumatic/subrelay/backend/internal/httpapi"
  "github.com/samumatic/subrelay/backend/internal/store/memory"
)

func main() {
  port := os.Getenv("PORT")
  if port == "" {
    port = "8080"
  }

  server := &http.Server{
    Addr:              ":" + port,
    Handler:           httpapi.NewServer(memory.New()).Routes(),
    ReadHeaderTimeout: 5 * time.Second,
  }

  shutdown := make(chan os.Signal, 1)
  signal.Notify(shutdown, syscall.SIGINT, syscall.SIGTERM)

  go func() {
    log.Printf("subrelay api listening on :%s", port)
    if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
      log.Fatalf("server error: %v", err)
    }
  }()

  <-shutdown
  ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
  defer cancel()

  if err := server.Shutdown(ctx); err != nil {
    log.Printf("shutdown error: %v", err)
  }
}
