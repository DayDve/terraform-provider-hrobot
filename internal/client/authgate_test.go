// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// getParallel runs n GET requests at once and returns their errors.
func getParallel(c *Client, n int) []error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			_, errs[i] = get[item](context.Background(), c, "/key/fp", "key")
		})
	}
	wg.Wait()
	return errs
}

// slow delays a handler so that parallel requests overlap with the one in flight.
func slow(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		h(w, r)
	}
}

func TestAuthGateRejectedCredentialsCostOneLogin(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, slow(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		respond(http.StatusUnauthorized, "")(w, r)
	}))

	for i, err := range getParallel(c, 10) {
		if !hasStatus(err, http.StatusUnauthorized) {
			t.Errorf("request %d: error = %v, want the 401", i, err)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("requests reaching the API = %d, want 1", calls.Load())
	}
}

func TestAuthGateVerifiedCredentialsRunInParallel(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, slow(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		respond(http.StatusOK, `{"key":{"name":"ok"}}`)(w, r)
	}))

	for i, err := range getParallel(c, 10) {
		if err != nil {
			t.Errorf("request %d: %v", i, err)
		}
	}
	if calls.Load() != 10 {
		t.Errorf("requests reaching the API = %d, want 10", calls.Load())
	}
}

func TestAuthGateTransportErrorLeavesCredentialsUnverified(t *testing.T) {
	h, calls := failing(1, dropConnection)
	c := newTestClient(t, h)

	if err := exec(context.Background(), c, http.MethodPost, "/key", nil); err == nil {
		t.Fatal("exec() succeeded despite the dropped connection")
	}
	if c.gate.verified {
		t.Fatal("credentials verified by a request that got no response")
	}
	if _, err := get[item](context.Background(), c, "/key/fp", "key"); err != nil {
		t.Fatalf("get() after the transport error: %v", err)
	}
	if !c.gate.verified || calls.Load() != 2 {
		t.Errorf("verified = %v, requests = %d; want true, 2", c.gate.verified, calls.Load())
	}
}

func TestAuthGateLaterRejectionStopsRequests(t *testing.T) {
	var revoked atomic.Bool
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if revoked.Load() {
			respond(http.StatusUnauthorized, "")(w, r)
			return
		}
		respond(http.StatusOK, `{"key":{"name":"ok"}}`)(w, r)
	})

	ctx := context.Background()
	if _, err := get[item](ctx, c, "/key/fp", "key"); err != nil {
		t.Fatalf("first get(): %v", err)
	}
	revoked.Store(true)
	for range 3 {
		if _, err := get[item](ctx, c, "/key/fp", "key"); !hasStatus(err, http.StatusUnauthorized) {
			t.Fatalf("get() after revocation: %v, want the 401", err)
		}
	}
	if calls.Load() != 2 {
		t.Errorf("requests reaching the API = %d, want 2", calls.Load())
	}
}

func TestAuthGateWaitHonoursContext(t *testing.T) {
	release := make(chan struct{})
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		<-release
		respond(http.StatusOK, `{"key":{"name":"ok"}}`)(w, r)
	})
	defer close(release)

	go func() { _, _ = get[item](context.Background(), c, "/key/fp", "key") }() // the probe, held by the handler
	for !probeInFlight(c) {
		time.Sleep(time.Millisecond)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := get[item](ctx, c, "/key/fp", "key"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting get() error = %v, want context.DeadlineExceeded", err)
	}
}

func probeInFlight(c *Client) bool {
	c.gate.mu.Lock()
	defer c.gate.mu.Unlock()
	return c.gate.probe != nil
}

// recordPaths returns a handler answering by path and the list of paths it was sent.
func recordPaths(answer func(path string) (status int, body string)) (handler http.HandlerFunc, sent func() []string) {
	var mu sync.Mutex
	var paths []string
	return func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			respond(answer(r.URL.Path))(w, r)
		}, func() []string {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(paths)
		}
}

func TestOrderingDisabledKeepsTheGateOpen(t *testing.T) {
	handler, sent := recordPaths(func(path string) (int, string) {
		if strings.HasPrefix(path, "/order/") {
			return http.StatusUnauthorized, `{"error":{"status":401,"code":"UNAUTHORIZED","message":"Unauthorized"}}`
		}
		return http.StatusOK, `{"key":{"name":"k"}}`
	})
	c := newTestClient(t, handler)

	for range 2 {
		_, err := get[item](t.Context(), c, "/order/server/product", "product")
		if err == nil || !strings.Contains(err.Error(), "enable ordering") {
			t.Errorf("order error = %v, want a hint to enable ordering", err)
		}
	}
	if _, err := get[item](t.Context(), c, "/key/fp", "key"); err != nil {
		t.Errorf("request after a disabled order = %v, want it sent", err)
	}
	want := []string{"/key", "/order/server/product", "/order/server/product", "/key/fp"}
	if got := sent(); !slices.Equal(got, want) {
		t.Errorf("sent %v, want %v", got, want)
	}
}

func TestOrderWithRejectedCredentialsIsNotSent(t *testing.T) {
	handler, sent := recordPaths(func(string) (int, string) { return http.StatusUnauthorized, "" })
	c := newTestClient(t, handler)

	for range 2 {
		_, err := get[item](t.Context(), c, "/order/server/product", "product")
		if err == nil || !strings.Contains(err.Error(), "check the webservice credentials") ||
			strings.Count(err.Error(), "not sent") != 1 {
			t.Errorf("order error = %v, want the credentials hint", err)
		}
	}
	if got := sent(); !slices.Equal(got, []string{"/key"}) {
		t.Errorf("sent %v, want only the credentials check", got)
	}
}

func TestOrderDuringMaintenanceIsNotSent(t *testing.T) {
	handler, sent := recordPaths(func(string) (int, string) { return http.StatusServiceUnavailable, "maintenance" })
	c := newTestClient(t, handler)

	if _, err := get[item](t.Context(), c, "/order/server/product", "product"); !hasStatus(err, http.StatusServiceUnavailable) {
		t.Errorf("order error = %v, want the 503", err)
	}
	if c.gate.verified {
		t.Error("credentials verified by a maintenance page")
	}
	for _, path := range sent() {
		if path != "/key" {
			t.Errorf("sent %s before the credentials were proven", path)
		}
	}
}
