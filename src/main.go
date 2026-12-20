// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

package main

import (
	"net/http"
	"os"
	"strings"
	"time"
)

func printVersion() {
	data, err := os.ReadFile("VERSION")
	if err != nil {
		Warnf("unable to read VERSION file: %v", err)
		return
	}
	version := strings.TrimSpace(string(data))
	Infof("software version: %s", version)
}

func main() {
	if err := run(); err != nil {
		Errorf("startup or shutdown failed: %v", err)
		os.Exit(1)
	}
}

func run() error {
	printVersion()

	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	Infof("render limit=%d queue=%d network=%t javascript=%t", cfg.MaxConcurrent, cfg.MaxQueue, cfg.AllowNetwork, cfg.AllowScripts)
	if cfg.NoSandbox && cfg.ChromeAutoStart {
		Warnf("Chromium sandbox explicitly disabled")
	}

	// Resolver: discovers Chrome websocket URL unless explicitly provided.
	resolver := newChromeResolver(cfg)
	pool := newSessionPool(cfg.CDPPoolSize)
	rendererPdf := newPDFRenderer(pool, cfg)
	var chrome wsResolver = resolver
	if cfg.ChromeAutoStart {
		manager := newManagedChrome(cfg, resolver, pool)
		chrome = manager
		defer manager.Close()
	} else {
		defer pool.close()
	}

	// Router.
	mux := http.NewServeMux()
	gate := newRenderGate(cfg)
	mux.HandleFunc(pathPDF, gate.handler(cfg, chrome, rendererPdf))
	if cfg.Metrics {
		mux.HandleFunc("GET /metrics", gate.metrics)
	}
	mux.HandleFunc(pathHealthz, healthHandler(chrome))

	// Server with sane defaults. Note: WriteTimeout is set to (request timeout + small buffer),
	// so handlers can use the full configured RequestTimeout.
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           loggingMiddleware(mux),
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       defaultReadTimeout,
		WriteTimeout:      cfg.RequestTimeout + 5*time.Second,
		IdleTimeout:       defaultIdleTimeout,
	}

	// Start server.
	return runServer(srv, cfg.Addr)
}
