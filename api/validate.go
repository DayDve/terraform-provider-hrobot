// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
)

// NewValidator returns a handler that validates every request and response passing
// through next against the spec and reports violations to onViolation; tests pass t.Errorf.
// A request outside the spec gets 404 and an invalid request gets 400 INVALID_INPUT,
// as from Robot; neither reaches next. An invalid response is still sent.
func NewValidator(ctx context.Context, next http.Handler, onViolation func(error)) (http.Handler, error) {
	doc, err := Load(ctx)
	if err != nil {
		return nil, err
	}
	doc.Servers = nil // match routes on whatever host the handler is served
	return newValidator(doc, next, onViolation)
}

func newValidator(doc *openapi3.T, next http.Handler, onViolation func(error)) (*validator, error) {
	router, err := legacy.NewRouter(doc)
	if err != nil {
		return nil, fmt.Errorf("routing the Robot API spec: %w", err)
	}
	return &validator{router: router, next: next, onViolation: onViolation}, nil
}

// validator checks every request and response against the spec. A violation is a bug:
// an invalid request in the client, an invalid response in the fake, or a spec that
// differs from the real API.
type validator struct {
	router      routers.Router
	next        http.Handler
	onViolation func(error)
}

func (v *validator) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	route, params, err := v.router.FindRoute(r)
	if err != nil {
		v.onViolation(fmt.Errorf("%s %s is not in the spec: %w", r.Method, r.URL.Path, err))
		WriteError(w, http.StatusNotFound, "NOT_FOUND", "Not found")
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
		WriteError(w, http.StatusBadRequest, "INVALID_INPUT", "invalid input")
		return
	}

	// Buffer the response to validate it before it is sent.
	rec := httptest.NewRecorder()
	v.next.ServeHTTP(rec, r)

	out := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: in,
		Status:                 rec.Code,
		Header:                 rec.Header(),
		Body:                   io.NopCloser(bytes.NewReader(rec.Body.Bytes())),
	}
	if err := openapi3filter.ValidateResponse(r.Context(), out); err != nil {
		v.onViolation(fmt.Errorf("%s %s: response violates the spec: %w", r.Method, r.URL.Path, err))
	}
	maps.Copy(w.Header(), rec.Header())
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

// WriteJSON sends v as a JSON response.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError sends a Robot error document.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, map[string]any{
		"error": map[string]any{"status": status, "code": code, "message": message},
	})
}
