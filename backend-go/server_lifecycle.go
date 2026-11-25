package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"
)

func serveWithGracefulShutdown(
	ctx context.Context,
	srv *http.Server,
	shutdownBudget time.Duration,
	onShutdown func(context.Context),
) error {
	if shutdownBudget <= 0 {
		shutdownBudget = 10 * time.Second
	}

	serverErrCh := make(chan error, 1)
	go func() {
		err := srv.ListenAndServe()
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- err
		}
		close(serverErrCh)
	}()

	select {
	case err := <-serverErrCh:
		if onShutdown != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownBudget)
			onShutdown(shutdownCtx)
			cancel()
		}
		return err
	case <-ctx.Done():
		log.Printf("🛑 Shutdown signal received, draining server...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownBudget)
		defer cancel()

		var shutdownErr error
		if err := srv.Shutdown(shutdownCtx); err != nil {
			shutdownErr = err
			log.Printf("⚠️ HTTP server graceful shutdown error: %v", err)
		}
		if onShutdown != nil {
			onShutdown(shutdownCtx)
		}
		select {
		case err := <-serverErrCh:
			if err != nil && shutdownErr == nil {
				shutdownErr = err
			}
		case <-shutdownCtx.Done():
		}
		return shutdownErr
	}
}
