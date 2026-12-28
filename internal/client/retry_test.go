// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	rateLimitBody   = `{"error":{"status":403,"code":"RATE_LIMIT_EXCEEDED","max_requests":200,"interval":3600,"message":"rate limit exceeded"}}`
	maintenanceBody = "<html>maintenance</html>"
)

// failing answers the first n requests with fail and the rest with 200 {"key":{"name":"ok"}}.
// It returns the handler and a counter of received requests.
func failing(n int32, fail http.HandlerFunc) (http.HandlerFunc, *atomic.Int32) {
	var calls atomic.Int32
	return func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= n {
			fail(w, r)
			return
		}
		respond(http.StatusOK, `{"key":{"name":"ok"}}`)(w, r)
	}, &calls
}

// dropConnection closes the connection without any response.
func dropConnection(w http.ResponseWriter, _ *http.Request) {
	if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = conn.Close()
	}
}

func TestRetrySucceeds(t *testing.T) {
	tests := []struct {
		name   string
		method string
		fail   http.HandlerFunc
	}{
		{"maintenance", http.MethodGet, respond(http.StatusServiceUnavailable, maintenanceBody)},
		{"rate limit on POST", http.MethodPost, respond(http.StatusForbidden, rateLimitBody)},
		{"transport error on GET", http.MethodGet, dropConnection},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, calls := failing(2, tt.fail)
			c := newTestClient(t, h)
			got, err := call[item](context.Background(), c, tt.method, "/key", nil, "key")
			if err != nil || got.Name != "ok" {
				t.Fatalf("call() = %+v, %v", got, err)
			}
			if calls.Load() < 3 {
				t.Errorf("requests = %d, want at least 3", calls.Load())
			}
		})
	}
}

func TestNoRetry(t *testing.T) {
	tests := []struct {
		name   string
		method string
		fail   http.HandlerFunc
	}{
		{"client error", http.MethodGet, respond(http.StatusBadRequest, `{"error":{"status":400,"code":"INVALID_INPUT","message":"invalid input"}}`)},
		{"unauthorized", http.MethodGet, respond(http.StatusUnauthorized, "")},
		{"forbidden without rate limit", http.MethodGet, respond(http.StatusForbidden, `{"error":{"status":403,"code":"FORBIDDEN","message":"no"}}`)},
		{"transport error on POST", http.MethodPost, dropConnection},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, calls := failing(1, tt.fail)
			c := newTestClient(t, h)
			if _, err := call[item](context.Background(), c, tt.method, "/key", nil, "key"); err == nil {
				t.Fatal("call() succeeded, want the first failure")
			}
			if calls.Load() != 1 {
				t.Errorf("requests = %d, want 1", calls.Load())
			}
		})
	}
}

func TestRetryGivesUp(t *testing.T) {
	c := newTestClient(t, respond(http.StatusForbidden, rateLimitBody))
	_, err := get[item](context.Background(), c, "/server", "server")

	var apiErr *Error
	if !errors.As(err, &apiErr) || !apiErr.isRateLimit() {
		t.Fatalf("error = %v, want the rate limit error", err)
	}
	for _, want := range []string{"gave up", "GET /server", "200 requests per 3600 s"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestRetryStopsOnCancel(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, maintenanceBody)
	})
	c.retry = retryPolicy{baseDelay: time.Hour, maxDelay: time.Hour, maxWait: time.Hour}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := get[item](ctx, c, "/server", "server")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "GET /server") {
		t.Fatalf("error = %v, want context.DeadlineExceeded for GET /server", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("returned after %s, want right after the cancellation", time.Since(start))
	}
}
