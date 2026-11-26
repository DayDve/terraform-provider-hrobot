package fake

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// serveFake sends a GET request to a fake built from the real spec.
func serveFake(t *testing.T, path, user, pass string) (status int, found *violations) {
	t.Helper()
	found = &violations{}
	f, err := New(t.Context(), found.report)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
	req.SetBasicAuth(user, pass)
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req)
	return rec.Code, found
}

func TestFakeRejectsWrongCredentials(t *testing.T) {
	status, found := serveFake(t, "/key", Username, "wrong")
	if status != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", status)
	}
	if found.count() != 0 {
		t.Errorf("violations = %v; a rejected login is not a spec violation", found.errs)
	}
}

func TestFakeReportsRoutesOutsideTheSpec(t *testing.T) {
	status, found := serveFake(t, "/key", Username, Password)
	if status != http.StatusNotFound {
		t.Errorf("status = %d, want 404", status)
	}
	if found.count() != 1 {
		t.Errorf("violations = %d, want 1", found.count())
	}
}
