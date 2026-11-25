package main

import (
	"context"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

func TestServeWithGracefulShutdown_CancelsArchiveWorkerAndClosesPool(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "shutdown_test.db")
	mgr, err := requestlog.NewManager(dbPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	mgr.ConfigureArchive(requestlog.ArchiveConfig{
		DatabaseURL: "postgres://user:pass@127.0.0.1:1/nonexistent?sslmode=disable",
		Interval:    50 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	mgr.StartArchiveWorker(ctx)

	srv := &http.Server{
		Addr:    "127.0.0.1:0",
		Handler: http.NewServeMux(),
	}

	var cleanupCalled atomic.Bool
	done := make(chan error, 1)
	go func() {
		done <- serveWithGracefulShutdown(ctx, srv, 2*time.Second, func(shutdownCtx context.Context) {
			mgr.StopListener()
			mgr.CloseArchive(shutdownCtx)
			cleanupCalled.Store(true)
		})
	}()

	time.Sleep(80 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveWithGracefulShutdown returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("graceful shutdown timed out")
	}

	if !cleanupCalled.Load() {
		t.Fatalf("expected onShutdown cleanup to execute")
	}
}
