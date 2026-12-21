// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPDFResponse(t *testing.T) {
	for _, tc := range []struct {
		code            int
		typ, body, want string
	}{
		{200, "application/pdf", "%PDF-1.7", ""},
		{200, "application/pdf", "error", "invalid-PDF"},
		{200, "text/html", "%PDF-1.7", "invalid-PDF"},
		{503, "text/plain", "busy", "503"},
		{429, "text/plain", "retry", "429"},
	} {
		client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
			data, _ := io.ReadAll(req.Body)
			if req.Method != "POST" || string(data) != "template" {
				t.Fatal("incorrect request")
			}
			return &http.Response{StatusCode: tc.code, Header: http.Header{"Content-Type": {tc.typ}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		got := request(t.Context(), client, config{url: "http://example.test/pdf", html: []byte("template")})
		if got != tc.want {
			t.Errorf("response %+v: got %q", tc, got)
		}
	}
}

func TestLimits(t *testing.T) {
	c := config{p95Limit: 2 * time.Second, errorLimit: 1}
	r := result{completed: 100, p95: 2 * time.Second, errorPct: 1}
	if !r.passes(c) {
		t.Fatal("threshold equality should pass")
	}
	r.errorPct = 1.01
	if r.passes(c) {
		t.Fatal("too many errors")
	}
	r.errorPct = 0
	r.p95++
	if r.passes(c) {
		t.Fatal("slow requests")
	}
	if (result{}).passes(c) {
		t.Fatal("empty result")
	}
}

func TestPercentile(t *testing.T) {
	var samples []time.Duration
	for i := 1; i <= 100; i++ {
		samples = append(samples, time.Duration(i)*time.Millisecond)
	}
	for _, p := range []int{50, 95, 99} {
		if got := percentile(samples, p); got != time.Duration(p)*time.Millisecond {
			t.Errorf("p%d: %v", p, got)
		}
	}
	if percentile(nil, 95) != 0 || percentile(samples[:3], 95) != 3*time.Millisecond {
		t.Fatal("small sample")
	}
}

func TestTimeout(t *testing.T) {
	client := &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded })}
	if got := request(t.Context(), client, config{url: "http://example.test"}); got != "timeout" {
		t.Fatal(got)
	}
}

func TestSettings(t *testing.T) {
	file := t.TempDir() + "/sample.html"
	if err := os.WriteFile(file, []byte("<h1>sample</h1>"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HTML_FILE", file)
	t.Setenv("HOST", "http://localhost:8080/")
	t.Setenv("ENDPOINT", "/api/v1/pdf?paper_format=A4")
	t.Setenv("LEVELS", "1,2,4")
	c, err := settings()
	if err != nil || len(c.levels) != 3 || string(c.html) != "<h1>sample</h1>" || c.url != "http://localhost:8080/api/v1/pdf?paper_format=A4" {
		t.Fatal(c, err)
	}
	for _, v := range []string{"1,1", "4,2", "0", "1,", "-1"} {
		t.Setenv("LEVELS", v)
		if _, err := settings(); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
}
