// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime/metrics"
	"sync/atomic"
	"time"
)

type renderGate struct {
	active, waiting             chan struct{}
	timeout                     time.Duration
	rejected, completed, failed atomic.Uint64
}

func newRenderGate(cfg config) *renderGate {
	return &renderGate{
		active:  make(chan struct{}, max(1, cfg.MaxConcurrent)),
		waiting: make(chan struct{}, cfg.MaxQueue),
		timeout: cfg.QueueTimeout,
	}
}

func (g *renderGate) enter(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case g.active <- struct{}{}:
		return true
	default:
	}
	select {
	case g.waiting <- struct{}{}:
		defer func() { <-g.waiting }()
	default:
		return false
	}
	timer := time.NewTimer(g.timeout)
	defer timer.Stop()
	select {
	case g.active <- struct{}{}:
		return true
	case <-timer.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func renderError(w http.ResponseWriter, ctx context.Context, err error, status int) {
	switch {
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() == context.DeadlineExceeded || isTimeout(err):
		status = http.StatusGatewayTimeout
	case errors.Is(err, errPDFLimit):
		status = http.StatusUnprocessableEntity
	}
	Errorf("request_id=%v status=%d error_type=%T", ctx.Value(requestIDKey{}), status, err)
	http.Error(w, http.StatusText(status), status)
}

func (g *renderGate) metrics(w http.ResponseWriter, r *http.Request) {
	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(samples)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, `pdfrest_active_requests %d
pdfrest_queued_requests %d
pdfrest_rejected_total %d
pdfrest_completed_total %d
pdfrest_failed_total %d
pdfrest_go_heap_bytes %d
`, len(g.active), len(g.waiting), g.rejected.Load(), g.completed.Load(), g.failed.Load(), samples[0].Value.Uint64())
}
