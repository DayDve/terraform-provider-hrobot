package fake

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers/legacy"
)

const validatorSpec = `
openapi: 3.1.0
info: {title: test, version: "1"}
paths:
  /key:
    post:
      requestBody:
        required: true
        content:
          application/x-www-form-urlencoded:
            schema:
              type: object
              required: [name]
              properties:
                name: {type: string}
                authorized_key: {type: array, items: {type: string}}
      responses:
        "201":
          description: created
          content:
            application/json:
              schema:
                type: object
                required: [key]
                properties:
                  key:
                    type: object
                    required: [name]
                    properties:
                      name: {type: string}
`

// violations collects reported spec violations.
type violations struct {
	mu   sync.Mutex
	errs []error
}

func (v *violations) report(err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.errs = append(v.errs, err)
}

func (v *violations) count() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.errs)
}

// serveValidated sends a request through a validator of validatorSpec wrapping handler
// and returns the response status and body.
func serveValidated(t *testing.T, handler http.HandlerFunc, method, path, form string) (status int, body string, found *violations) {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData([]byte(validatorSpec))
	if err != nil {
		t.Fatal(err)
	}
	router, err := legacy.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}
	found = &violations{}
	srv := httptest.NewServer(&validator{router: router, next: handler, onViolation: found.report})
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(form))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(data), found
}

func createdKey(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	writeJSON(w, http.StatusCreated, map[string]any{"key": map[string]any{"name": r.PostForm.Get("name")}})
}

func TestValidatorPassesValidExchange(t *testing.T) {
	status, body, found := serveValidated(t, createdKey, http.MethodPost, "/key", "name=k1&authorized_key[]=a")
	if status != http.StatusCreated || !strings.Contains(body, `"k1"`) {
		t.Errorf("response = %d %s; the handler must see the request body", status, body)
	}
	if found.count() != 0 {
		t.Errorf("violations = %v", found.errs)
	}
}

func TestValidatorRejectsInvalidRequest(t *testing.T) {
	status, body, found := serveValidated(t, createdKey, http.MethodPost, "/key", "authorized_key[]=a")
	if status != http.StatusBadRequest || !strings.Contains(body, "INVALID_INPUT") {
		t.Errorf("response = %d %s, want 400 INVALID_INPUT", status, body)
	}
	if found.count() != 1 {
		t.Errorf("violations = %d, want 1", found.count())
	}
}

func TestValidatorReportsInvalidResponse(t *testing.T) {
	handler := func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusCreated, map[string]any{"key": map[string]any{"name": 42}})
	}
	status, _, found := serveValidated(t, handler, http.MethodPost, "/key", "name=k1")
	if status != http.StatusCreated {
		t.Errorf("status = %d, the response must still be sent", status)
	}
	if found.count() != 1 {
		t.Errorf("violations = %d, want 1", found.count())
	}
}

func TestValidatorReportsUnknownRoute(t *testing.T) {
	status, _, found := serveValidated(t, createdKey, http.MethodGet, "/server", "")
	if status != http.StatusNotFound {
		t.Errorf("status = %d, want 404", status)
	}
	if found.count() != 1 {
		t.Errorf("violations = %d, want 1", found.count())
	}
}
