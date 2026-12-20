// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsolatedRendering(t *testing.T) {
	if os.Getenv("TEST_CHROME") != "1" {
		t.Skip("set TEST_CHROME=1 for real browser tests")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + l.Addr().String()
	l.Close()
	binary, err := resolveChromeBinary(os.Getenv("CHROME_BIN"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Browser executable: %s", binary)
	cfg := config{
		ChromeBinary:          binary,
		ChromeEndpoint:        endpoint,
		ChromeAutoStart:       true,
		ChromeStartupTimeout:  30 * time.Second,
		ChromeShutdownTimeout: 5 * time.Second,
		MaxPDFBytes:           1 << 20,
	}
	pool := newSessionPool(1)
	// Keep browser diagnostics in the test output only, for both launches.
	testManager := func(cfg config) *managedChrome {
		m := newManagedChrome(cfg, newChromeResolver(cfg), pool)
		m.process.(*chromeProcess).stderr = os.Stderr
		return m
	}
	manager := testManager(cfg)
	defer manager.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	ws, release, err := manager.acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var requests, fonts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/font.woff2" {
			fonts.Add(1)
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	html := fmt.Sprintf(`<style>@font-face{font-family:Test;src:url("%[1]s/font.woff2")}h1{font-family:Test}</style><h1>test</h1><img src="%[1]s/logo.png">`, server.URL)
	for i := 0; i < 2; i++ {
		pdf, _, err := renderPDF(ctx, pool, cfg, ws, html, 150*time.Millisecond, pdfOptions{WaitForFonts: boolPtr(true), OmitBackground: boolPtr(true)})
		if err != nil || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
			t.Fatalf("render %d: %v, bytes %d", i, err, len(pdf))
		}
	}
	if requests.Load() != 0 {
		t.Fatal("unexpected network access")
	}
	cfg.MaxPDFBytes = 10
	if _, _, err := renderPDF(ctx, pool, cfg, ws, "<body>test</body>", 0, pdfOptions{}); !errors.Is(err, errPDFLimit) {
		t.Fatalf("PDF limit: %v", err)
	}
	cfg.MaxPDFBytes = 1 << 20
	release()
	manager.Close()
	t.Setenv("ALLOW_NETWORK", "")
	defaults, err := loadConfig()
	if err != nil || !defaults.AllowNetwork {
		t.Fatalf("external resources should load by default: %v", err)
	}
	cfg.AllowNetwork = defaults.AllowNetwork
	manager = testManager(cfg)
	defer manager.Close()
	ws, release, err = manager.acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, _, err := renderPDF(ctx, pool, cfg, ws, html, 300*time.Millisecond, pdfOptions{}); err != nil {
		t.Fatal(err)
	}
	if fonts.Load() == 0 || requests.Load() <= fonts.Load() {
		t.Fatal("expected both font and image requests")
	}
	// Check the per-context policy without the managed browser DNS restriction.
	offline := cfg
	offline.AllowNetwork = false
	beforeOffline := requests.Load()
	if _, _, err := renderPDF(ctx, pool, offline, ws, html, 300*time.Millisecond, pdfOptions{}); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != beforeOffline {
		t.Fatal("context network restriction failed")
	}
	// Use a separate local resource to verify the page script opt-in.
	script := fmt.Sprintf(`<body><script>new Image().src="%s/script"</script></body>`, server.URL)
	before := requests.Load()
	for _, enabled := range []bool{false, true} {
		cfg.AllowScripts = enabled
		if _, _, err := renderPDF(ctx, pool, cfg, ws, script, 300*time.Millisecond, pdfOptions{}); err != nil {
			t.Fatal(err)
		}
		if (requests.Load() > before) != enabled {
			t.Fatalf("script setting ignored: %t", enabled)
		}
	}
	var lastID string
	for i := 0; i < 2; i++ {
		s, err := pool.acquire(ctx, ws, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if s.contextID == lastID {
			t.Fatal("context was reused")
		}
		lastID = s.contextID
		client := s.client
		pool.release(s, true)
		var contexts struct {
			IDs []string `json:"browserContextIds"`
		}
		if err := client.Call(ctx, "", "Target.getBrowserContexts", nil, &contexts); err != nil || len(contexts.IDs) > 0 {
			t.Fatalf("contexts remain: %v %v", contexts.IDs, err)
		}
	}
}

func TestFrameLimits(t *testing.T) {
	for _, header := range [][]byte{{0x81, 127, 0, 0, 0, 0, 0, 128, 0, 1}, {0x81, 128}, {9, 0}, {0xc1, 0}} {
		c := cdpClient{br: bufio.NewReader(bytes.NewReader(header))}
		if _, _, _, err := c.readFrame(); err == nil {
			t.Fatalf("accepted %v", header)
		}
	}
}
func TestDecodeLimit(t *testing.T) {
	if _, err := decodePDF("YWJj", 2); !errors.Is(err, errPDFLimit) {
		t.Fatal(err)
	}
	if _, err := decodePDF("YQ==", 1); err != nil {
		t.Fatal(err)
	}
}

func TestGate(t *testing.T) {
	gate := newRenderGate(config{MaxConcurrent: 1, MaxQueue: 1, QueueTimeout: 20 * time.Millisecond})
	ctx := context.Background()
	if !gate.enter(ctx) || gate.enter(ctx) {
		t.Fatal("capacity or timeout")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if gate.enter(cancelled) || len(gate.waiting) != 0 {
		t.Fatal("cancelled request retained")
	}
	<-gate.active
	if !gate.enter(ctx) {
		t.Fatal("slot not recovered")
	}
}

func TestRequestLimits(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{context.DeadlineExceeded, 504}, {errPDFLimit, 422}} {
		handler := loggingMiddleware(pdfHandler(config{MaxBodyBytes: 10, RequestTimeout: time.Second}, stubResolver{ws: "ws://test"}, func(ctx context.Context, ws, html string, d time.Duration, opt pdfOptions) ([]byte, time.Duration, error) {
			if ctx.Value(requestIDKey{}) == nil {
				t.Error("missing request id")
			}
			return nil, 0, tc.err
		}))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("POST", pathPDF, strings.NewReader("test")))
		if rec.Code != tc.status || rec.Header().Get("X-Request-ID") == "" {
			t.Fatal(rec.Code)
		}
	}
}

func TestInvalidSettings(t *testing.T) {
	for key, value := range map[string]string{"CHROME_WS": "ws://localhost/devtools/page/1", "MAX_PDF_BYTES": "0", "CDP_POOL_SIZE": "-1", "MAX_CONCURRENT_RENDERS": "0", "ALLOW_NETWORK": "maybe", "REQUEST_TIMEOUT": "-1s", "CHROME_ENDPOINT": "http://0.0.0.0:9222"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv("CHROME_WS", "")
			t.Setenv("CHROME_AUTO_START", "true")
			t.Setenv(key, value)
			if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatal(err)
			}
		})
	}
}

func TestBusyAndMetrics(t *testing.T) {
	cfg := config{MaxConcurrent: 1, MaxQueue: 0, RequestTimeout: time.Second, MaxBodyBytes: 10}
	gate := newRenderGate(cfg)
	if !gate.enter(context.Background()) {
		t.Fatal("first request rejected")
	}
	handler := gate.handler(cfg, stubResolver{}, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("POST", pathPDF, strings.NewReader("x")))
	if rec.Code != 503 || rec.Header().Get("Retry-After") == "" {
		t.Fatal(rec.Code)
	}
	rec = httptest.NewRecorder()
	gate.metrics(rec, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(rec.Body.String(), "pdfrest_rejected_total 1") || !strings.Contains(rec.Body.String(), "pdfrest_active_requests 1") {
		t.Fatal(rec.Body.String())
	}
}

func TestCancelledCallClosesSocket(t *testing.T) {
	local, remote := net.Pipe()
	defer local.Close()
	defer remote.Close()
	c := cdpClient{conn: local, br: bufio.NewReader(local)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Call(ctx, "", "Browser.getVersion", nil, nil) }()
	remote.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := remote.Read(make([]byte, 512)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("call succeeded after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("read blocked after cancellation")
	}
}

func TestFragmentedMessageLimit(t *testing.T) {
	var frames bytes.Buffer
	chunk := make([]byte, maxFrameBytes)
	for i := 0; i < 2; i++ {
		frames.Write([]byte{byte(1 - i), 127, 0, 0, 0, 0, 0, 128, 0, 0})
		frames.Write(chunk)
	}
	frames.Write([]byte{128, 1, 'x'})
	client := cdpClient{br: bufio.NewReader(&frames)}
	if _, err := client.readMessage(); err == nil || err.Error() != "websocket message too large" {
		t.Fatal(err)
	}
}

func TestInvalidListener(t *testing.T) {
	if err := runServer(&http.Server{Addr: "bad-address"}, "bad-address"); err == nil {
		t.Fatal("listen error lost")
	}
}
