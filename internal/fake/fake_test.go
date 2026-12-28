// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

// newClient returns a client of a new fake, polling without delay.
func newClient(t *testing.T, opts ...Option) *client.Client {
	t.Helper()
	return client.New(client.Config{Endpoint: Start(t, opts...), Username: Username, Password: Password, PollInterval: time.Millisecond})
}

// serveFake sends a GET request to a fake built from the real spec.
func serveFake(t *testing.T, path, user, pass string) (status int, violations []error) {
	t.Helper()
	f, err := New(t.Context(), func(err error) { violations = append(violations, err) })
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
	req.SetBasicAuth(user, pass)
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	return rec.Code, violations
}

func TestFakeRejectsWrongCredentials(t *testing.T) {
	status, violations := serveFake(t, "/key", Username, "wrong")
	if status != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", status)
	}
	if len(violations) != 0 {
		t.Errorf("violations = %v; a rejected login is not a spec violation", violations)
	}
}

func TestFakeReportsRoutesOutsideTheSpec(t *testing.T) {
	status, violations := serveFake(t, "/nonexistent", Username, Password)
	if status != http.StatusNotFound {
		t.Errorf("status = %d, want 404", status)
	}
	if len(violations) != 1 {
		t.Errorf("violations = %v, want 1", violations)
	}
}
