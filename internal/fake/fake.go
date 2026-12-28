// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

// Credentials the fake accepts.
const (
	Username = "robot"
	Password = "secret"
)

// Fake is an in-memory Robot webservice.
type Fake struct {
	handler http.Handler
}

// Option configures a new fake.
type Option func(*options)

type options struct {
	servers       []Server
	products      []Product
	lots          []AuctionLot
	vswitches     []VSwitch
	deliveryAfter int
}

// New returns a fake that reports spec violations to onViolation; tests pass t.Errorf.
func New(ctx context.Context, onViolation func(error), opts ...Option) (*Fake, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	mux := http.NewServeMux()
	registerServers(mux, &o, registerKeys(mux))
	validated, err := api.NewValidator(ctx, mux, onViolation)
	if err != nil {
		return nil, err
	}
	return &Fake{handler: basicAuth(validated)}, nil
}

// Start serves a new fake until the end of the test and returns its URL.
// Spec violations fail the test.
func Start(t testing.TB, opts ...Option) string {
	t.Helper()
	f, err := New(t.Context(), func(err error) { t.Errorf("fake Robot API: %v", err) }, opts...)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return srv.URL
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.handler.ServeHTTP(w, r)
}

// basicAuth rejects requests without the fake's credentials, as Robot does.
func basicAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != Username || pass != Password {
			api.WriteError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}
