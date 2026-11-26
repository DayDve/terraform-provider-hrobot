package fake

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
)

// validator checks every request and response against the spec. A violation is a bug:
// an invalid request in the client, an invalid response or an unknown route in the fake.
type validator struct {
	router      routers.Router
	next        http.Handler
	onViolation func(error)
}

func (v *validator) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route, params, err := v.router.FindRoute(r)
	if err != nil {
		v.onViolation(fmt.Errorf("%s %s is not in the spec: %w", r.Method, r.URL.Path, err))
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Not found")
		return
	}

	in := &openapi3filter.RequestValidationInput{
		Request:    r,
		PathParams: params,
		Route:      route,
		Options: &openapi3filter.Options{
			AuthenticationFunc:    openapi3filter.NoopAuthenticationFunc, // checked by basicAuth
			IncludeResponseStatus: true,
		},
	}
	if err := openapi3filter.ValidateRequest(r.Context(), in); err != nil {
		v.onViolation(fmt.Errorf("%s %s: request violates the spec: %w", r.Method, r.URL.Path, err))
		writeError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid input")
		return
	}

	rec := &recorder{header: http.Header{}, status: http.StatusOK}
	v.next.ServeHTTP(rec, r)

	out := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: in,
		Status:                 rec.status,
		Header:                 rec.header,
		Body:                   io.NopCloser(bytes.NewReader(rec.body.Bytes())),
	}
	if err := openapi3filter.ValidateResponse(r.Context(), out); err != nil {
		v.onViolation(fmt.Errorf("%s %s: response violates the spec: %w", r.Method, r.URL.Path, err))
	}
	rec.copyTo(w)
}

// recorder buffers a response so that it can be validated before it is sent.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) WriteHeader(status int)      { r.status = status }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }

func (r *recorder) copyTo(w http.ResponseWriter) {
	for k, v := range r.header {
		w.Header()[k] = v
	}
	w.WriteHeader(r.status)
	_, _ = w.Write(r.body.Bytes())
}

// writeJSON sends v as a JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError sends a Robot error document.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"status": status, "code": code, "message": message},
	})
}
