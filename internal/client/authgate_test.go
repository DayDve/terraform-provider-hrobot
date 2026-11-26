package client

import (
	"context"
	"errors"
	"net/http"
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
