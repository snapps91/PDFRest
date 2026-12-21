// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

// Command benchmark measures closed-loop PDF throughput at increasing concurrency.
package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type config struct {
	url                                          string
	html                                         []byte
	levels                                       []int
	warmup, duration, confirm, timeout, p95Limit time.Duration
	errorLimit                                   float64
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func settings() (config, error) {
	var c config
	c.url = strings.TrimRight(env("HOST", "http://127.0.0.1:8080"), "/") + "/" + strings.TrimLeft(env("ENDPOINT", "/api/v1/pdf"), "/")
	u, err := url.Parse(c.url)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return c, errors.New("invalid HOST or ENDPOINT")
	}
	c.html = []byte(`<!doctype html><meta charset="utf-8"><title>Bench</title><h1>Benchmark</h1><p>PDF render test</p>`)
	if file := os.Getenv("HTML_FILE"); file != "" {
		c.html, err = os.ReadFile(file)
		if err != nil {
			return c, err
		}
		if len(c.html) == 0 {
			return c, errors.New("empty HTML_FILE")
		}
	}
	for _, raw := range strings.Split(env("LEVELS", env("CONCURRENCY", "1,2,4,8,12,16,20,24,28,32")), ",") {
		n, e := strconv.Atoi(strings.TrimSpace(raw))
		if e != nil || n < 1 || n > 1024 || (len(c.levels) > 0 && n <= c.levels[len(c.levels)-1]) {
			return c, errors.New("use increasing concurrency levels from 1 to 1024")
		}
		c.levels = append(c.levels, n)
	}
	var invalid error
	duration := func(name, def string, unit time.Duration) time.Duration {
		n, e := strconv.Atoi(env(name, def))
		if e != nil || n < 1 || n > int(time.Hour/unit) {
			invalid = fmt.Errorf("invalid %s", name)
		}
		return time.Duration(n) * unit
	}
	c.warmup = duration("WARMUP_SECONDS", "2", time.Second)
	c.duration = duration("DURATION_SECONDS", "10", time.Second)
	c.confirm = duration("CONFIRM_SECONDS", "20", time.Second)
	c.timeout = duration("CURL_TIMEOUT", "60", time.Second)
	c.p95Limit = duration("MAX_P95_MS", "2000", time.Millisecond)
	c.errorLimit, err = strconv.ParseFloat(env("MAX_ERROR_PCT", "0"), 64)
	if err != nil || math.IsNaN(c.errorLimit) || c.errorLimit < 0 || c.errorLimit >= 100 {
		return c, errors.New("invalid MAX_ERROR_PCT")
	}
	return c, invalid
}

// Drain the response before recording latency so connections can be reused.
func request(ctx context.Context, client *http.Client, c config) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(c.html))
	if err != nil {
		return "request"
	}
	req.Header.Set("Content-Type", "text/html; charset=utf-8")
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "timeout"
		}
		return "connection"
	}
	defer resp.Body.Close()
	var prefix [5]byte
	_, headErr := io.ReadFull(resp.Body, prefix[:])
	_, readErr := io.Copy(io.Discard, resp.Body)
	if errors.Is(headErr, context.DeadlineExceeded) || errors.Is(readErr, context.DeadlineExceeded) {
		return "timeout"
	}
	if resp.StatusCode != 200 {
		return strconv.Itoa(resp.StatusCode)
	}
	typ, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	if readErr != nil || headErr != nil || string(prefix[:]) != "%PDF-" || !strings.EqualFold(typ, "application/pdf") {
		return "invalid-PDF"
	}
	return ""
}

type result struct {
	workers, completed, total int
	rate, errorPct            float64
	p50, p95, p99             time.Duration
	failures                  map[string]int
}

func (r result) passes(c config) bool {
	return r.completed > 0 && r.errorPct <= c.errorLimit && r.p95 <= c.p95Limit
}

func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[(len(sorted)*p-1)/100]
}

func measure(ctx context.Context, client *http.Client, c config, n int, d time.Duration) result {
	r := result{workers: n, failures: make(map[string]int)}
	var latency []time.Duration
	var mu sync.Mutex
	var wg sync.WaitGroup
	start := time.Now().Add(c.warmup)
	end := start.Add(d)
	for range n {
		wg.Go(func() {
			for ctx.Err() == nil {
				sent := time.Now()
				if !sent.Before(end) {
					return
				}
				status := request(ctx, client, c)
				done := time.Now()
				// Count completions only inside the timed window. Include outstanding
				// requests in the quality checks so slow responses cannot disappear.
				if !done.Before(start) {
					mu.Lock()
					r.total++
					if status == "" {
						if done.Before(end) {
							r.completed++
						}
						latency = append(latency, done.Sub(sent))
					} else {
						r.failures[status]++
					}
					mu.Unlock()
				}
				if status != "" {
					time.Sleep(100 * time.Millisecond)
				}
			}
		})
	}
	wg.Wait()
	r.rate = float64(r.completed) / d.Seconds()
	r.errorPct = 100 * float64(r.total-len(latency)) / float64(max(1, r.total))
	slices.Sort(latency)
	r.p50 = percentile(latency, 50)
	r.p95 = percentile(latency, 95)
	r.p99 = percentile(latency, 99)
	return r
}

func run() error {
	c, err := settings()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = c.levels[len(c.levels)-1]
	tr.MaxIdleConns = tr.MaxIdleConnsPerHost
	client := &http.Client{Transport: tr, Timeout: c.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	fmt.Printf("Target %s | HTML %d bytes | levels %v\n", c.url, len(c.html), c.levels)
	fmt.Printf("Warm-up %s per level | measure %s | confirm %s | p95 <= %s | errors <= %g%%\n", c.warmup, c.duration, c.confirm, c.p95Limit, c.errorLimit)
	if failure := request(ctx, client, c); failure != "" {
		return fmt.Errorf("initial PDF request failed: %s", failure)
	}
	stage := func(label string, n int, d time.Duration) result {
		fmt.Printf("%-7s %3d clients ... ", label, n)
		r := measure(ctx, client, c, n, d)
		state := "PASS"
		if !r.passes(c) {
			state = "FAIL"
		}
		fmt.Printf("%4d PDFs | %6.2f PDF/s | p50/p95/p99 %d/%d/%d ms | errors %.2f%% | %s", r.completed, r.rate, r.p50.Milliseconds(), r.p95.Milliseconds(), r.p99.Milliseconds(), r.errorPct, state)
		if len(r.failures) > 0 {
			fmt.Printf(" %v", r.failures)
		}
		fmt.Println()
		return r
	}
	var passed []result
	var peak result
	for _, n := range c.levels {
		r := stage("Load", n, c.duration)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if peak.workers == 0 || r.rate > peak.rate {
			peak = r
		}
		if !r.passes(c) {
			break
		}
		passed = append(passed, r)
	}
	fmt.Printf("Peak observed: %.2f PDF/s at %d clients\n", peak.rate, peak.workers)
	slices.SortStableFunc(passed, func(a, b result) int { return cmp.Compare(b.rate, a.rate) })
	for _, candidate := range passed {
		check := stage("Confirm", candidate.workers, c.confirm)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if check.passes(c) {
			fmt.Printf("Confirmed capacity: %.2f PDF/s at %d clients (lower of both runs)\n", min(check.rate, candidate.rate), candidate.workers)
			if candidate.workers == c.levels[len(c.levels)-1] {
				fmt.Println("Best result at the highest tested level. Increase LEVELS to explore higher loads.")
			}
			return nil
		}
	}
	return errors.New("no load level confirmed within limits")
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
