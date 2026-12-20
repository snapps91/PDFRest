// Copyright 2026 - Giacomo Failla <failla.giacomo@gmail.com>
// MIT License. See LICENSE file for details.

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

type jsonLogWriter struct {
	out io.Writer
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write writes the given byte slice p to the jsonLogWriter.
// It locks the writer to ensure thread safety, then attempts to
// write the data to an internal buffer. It processes the buffer
// line by line, encoding each line as a JSON object with a timestamp,
// log level, and message. If a line is successfully processed, it
// is written to the output. The function returns the number of bytes
// written and any error encountered during the process.
func (w *jsonLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, err := w.buf.Write(p); err != nil {
		return len(p), err
	}

	for {
		data := w.buf.Bytes()
		idx := bytes.IndexByte(data, '\n')
		if idx == -1 {
			break
		}

		line := string(data[:idx])
		w.buf.Next(idx + 1)
		if line == "" {
			continue
		}

		level, msg := parseLogLine(line)
		payload := map[string]string{
			"time":  time.Now().Format(time.RFC3339Nano),
			"level": level,
			"msg":   msg,
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return len(p), err
		}
		if _, err := w.out.Write(append(encoded, '\n')); err != nil {
			return len(p), err
		}
	}

	return len(p), nil
}

func init() {
	log.SetFlags(0)
	// Set the log output to our custom JSON log writer
	log.SetOutput(&jsonLogWriter{out: os.Stderr})
}

func parseLogLine(line string) (string, string) {
	level := "info"
	msg := line
	if !strings.HasPrefix(line, "level=") {
		return level, msg
	}
	splitAt := strings.IndexByte(line, ' ')
	if splitAt == -1 {
		return strings.TrimPrefix(line, "level="), ""
	}
	level = strings.TrimPrefix(line[:splitAt], "level=")
	msg = strings.TrimSpace(line[splitAt+1:])
	return level, msg
}

func logf(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Printf("level=%s %s", level, msg)
}

func Infof(format string, args ...any) {
	logf("info", format, args...)
}

func Warnf(format string, args ...any) {
	logf("warning", format, args...)
}

func Errorf(format string, args ...any) {
	logf("error", format, args...)
}

func Debugf(format string, args ...any) {
	logf("debug", format, args...)
}

type requestIDKey struct{}

// loggingMiddleware logs method/path/status/duration.
// It wraps the ResponseWriter to capture the status code.
func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		requestID := newRequestID()
		w.Header().Set("X-Request-ID", requestID)
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, requestID))

		rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)

		if r.URL.Path == pathPDF && r.Method == http.MethodPost {

			pdfTime := "-"
			if rw.pdfTimeSet {
				pdfTime = rw.pdfTime.String()
			}
			Infof("%s %s %d %s request_id=%s PDF_TIME=%s", r.Method, r.URL.Path, rw.status, time.Since(start), requestID, pdfTime)
			return
		}

		Infof("%s %q %d %s request_id=%s", r.Method, r.URL.Path, rw.status, time.Since(start), requestID)
	})
}

// newRequestID generates a unique request identifier.
// It prefers a cryptographically secure random 16-byte value encoded as hex.
// If random data cannot be read, it falls back to a time-based identifier
// formatted as "req-<unix-nanoseconds>".
func newRequestID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

// responseWriter wraps an http.ResponseWriter to capture additional response
// metadata for logging/metrics.
//
// It records the final HTTP status code written for the response, and optionally
// tracks the time spent in PDF processing. The pdfTimeSet flag indicates whether
// pdfTime has been explicitly recorded, allowing callers to distinguish a real
// measured duration from the zero value.
type responseWriter struct {
	http.ResponseWriter
	status     int
	pdfTime    time.Duration
	pdfTimeSet bool
}

// WriteHeader records the HTTP status code and forwards it to the underlying
// ResponseWriter.
//
// This allows middleware to capture the final status code written for the
// response.
func (rw *responseWriter) WriteHeader(status int) {
	rw.status = status
	rw.ResponseWriter.WriteHeader(status)
}
func (rw *responseWriter) Unwrap() http.ResponseWriter { return rw.ResponseWriter }
