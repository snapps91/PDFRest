// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

// runServer starts the provided HTTP server and blocks until it receives either:
//   - an OS interrupt/termination signal (SIGINT, SIGTERM), or
//   - a non-graceful server error from ListenAndServe.
//
// It logs the listening address, then attempts a graceful shutdown using
// srv.Shutdown with an extra grace period after the configured write timeout.
func runServer(srv *http.Server, addr string) error {
	serverErr := make(chan error, 1)

	go func() {
		Infof("listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	// Listen for OS signals.
	stop := make(chan os.Signal, 1)
	defer signal.Stop(stop)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	// Block until signal or server error.
	select {
	case sig := <-stop:
		Infof("shutting down on signal: %s", sig)
	case err := <-serverErr:
		return err
	}

	// Graceful shutdown.
	ctx, cancel := context.WithTimeout(context.Background(), srv.WriteTimeout+defaultShutdownTimeout)
	defer cancel()
	return srv.Shutdown(ctx)
}
