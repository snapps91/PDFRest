// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

package main

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"time"
)

func loadConfig() (config, error) {
	var invalid error
	check := func(key string, valid bool) {
		if !valid && invalid == nil {
			invalid = fmt.Errorf("invalid %s", key)
		}
	}
	env := func(key, fallback string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return fallback
	}
	flag := func(key string, fallback bool) bool {
		v, err := strconv.ParseBool(env(key, strconv.FormatBool(fallback)))
		check(key, err == nil)
		return v
	}
	duration := func(key string, fallback, minTime, maxTime time.Duration) time.Duration {
		v, err := time.ParseDuration(env(key, fallback.String()))
		check(key, err == nil && v >= minTime && v <= maxTime)
		return v
	}
	number := func(key string, fallback, low, high int) int {
		v, err := strconv.Atoi(env(key, strconv.Itoa(fallback)))
		check(key, err == nil && v >= low && v <= high)
		return v
	}
	cfg := config{
		Addr:                  env("ADDR", ":8080"),
		ChromeEndpoint:        env("CHROME_ENDPOINT", "http://127.0.0.1:9222"),
		ChromeWS:              os.Getenv("CHROME_WS"),
		ChromeAutoStart:       flag("CHROME_AUTO_START", true) && os.Getenv("CHROME_WS") == "",
		ChromeBinary:          os.Getenv("CHROME_BIN"),
		ChromeUserDataDir:     os.Getenv("CHROME_USER_DATA_DIR"),
		ChromeIdleTimeout:     duration("CHROME_IDLE_TIMEOUT", defaultChromeIdleTimeout, 0, 365*24*time.Hour),
		ChromeStartupTimeout:  duration("CHROME_STARTUP_TIMEOUT", defaultChromeStartupTimeout, time.Millisecond, time.Hour),
		ChromeShutdownTimeout: duration("CHROME_SHUTDOWN_TIMEOUT", defaultChromeShutdownTimeout, time.Millisecond, time.Hour),
		RequestTimeout:        duration("REQUEST_TIMEOUT", 30*time.Second, time.Millisecond, time.Hour),
		PDFWait:               duration("PDF_WAIT", 0, 0, time.Hour),
		MaxBodyBytes:          int64(number("MAX_BODY_BYTES", 5<<20, 1, 128<<20)),
		MaxPDFBytes:           number("MAX_PDF_BYTES", 32<<20, 1, 512<<20),
		CDPPoolSize:           number("CDP_POOL_SIZE", 4, 0, 256),
		MaxConcurrent:         number("MAX_CONCURRENT_RENDERS", 4, 1, 256),
		MaxQueue:              number("MAX_QUEUE_SIZE", 20, 0, 10000),
		QueueTimeout:          duration("QUEUE_TIMEOUT", 5*time.Second, time.Millisecond, time.Hour),
		NoSandbox:             flag("CHROME_NO_SANDBOX", false),
		AllowNetwork:          flag("ALLOW_NETWORK", true),
		Metrics:               flag("ENABLE_METRICS", false),
		AllowScripts:          flag("ALLOW_JAVASCRIPT", false),
	}
	check("PDF_WAIT", cfg.PDFWait < cfg.RequestTimeout)
	if cfg.ChromeWS != "" {
		check("CHROME_WS", browserEndpoint(cfg.ChromeWS))
	} else if cfg.ChromeAutoStart {
		host, port, err := chromeDebugAddress(cfg.ChromeEndpoint)
		n, e := strconv.Atoi(port)
		check("CHROME_ENDPOINT", err == nil && net.ParseIP(host).IsLoopback() && e == nil && n > 0 && n <= 65535)
	} else {
		u, err := url.Parse(cfg.ChromeEndpoint)
		check("CHROME_ENDPOINT", err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "")
	}
	return cfg, invalid
}
