// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const (
	codeRateLimitExceeded = "RATE_LIMIT_EXCEEDED"
	maxErrorBodyLen       = 200
)

// Error is a non-2xx response of the Robot API.
type Error struct {
	Method  string
	Path    string
	Status  int
	Code    string
	Message string
	// Missing and Invalid list input parameters of an INVALID_INPUT error.
	Missing []string
	Invalid []string
	// MaxRequests per Interval seconds describe the limit of a RATE_LIMIT_EXCEEDED error.
	MaxRequests int
	Interval    int
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: %d", e.Method, e.Path, e.Status)
	if e.Code != "" {
		b.WriteString(" " + e.Code)
	}
	b.WriteString(": " + e.Message)
	if len(e.Missing) > 0 {
		b.WriteString("; missing: " + strings.Join(e.Missing, ", "))
	}
	if len(e.Invalid) > 0 {
		b.WriteString("; invalid: " + strings.Join(e.Invalid, ", "))
	}
	if e.MaxRequests > 0 {
		fmt.Fprintf(&b, " (limit: %d requests per %d s)", e.MaxRequests, e.Interval)
	}
	switch {
	case e.Status == http.StatusUnauthorized && isOrderPath(e.Path):
		b.WriteString(" (enable ordering in Robot: Administration → Settings → Web Service Settings → Ordering)")
	case e.Status == http.StatusUnauthorized:
		b.WriteString(" (check the webservice credentials: 3 failed logins block the IP for 10 minutes)")
	}
	return b.String()
}

// IsAPIError reports whether err is an answer of the Robot API. The outcome of a request
// that failed with any other error is unknown: the API may have processed it.
func IsAPIError(err error) bool {
	var apiErr *Error
	return errors.As(err, &apiErr)
}

// IsNotFound reports whether err is a 404 response of the Robot API.
func IsNotFound(err error) bool {
	return hasStatus(err, http.StatusNotFound)
}

// IsAlreadyCancelled reports whether err refuses a cancellation of something cancelled before.
func IsAlreadyCancelled(err error) bool {
	return hasCode(err, "CONFLICT")
}

func hasStatus(err error, status int) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) && apiErr.Status == status
}

func hasCode(err error, code string) bool {
	var apiErr *Error
	return errors.As(err, &apiErr) && apiErr.Code == code
}

func (e *Error) isRateLimit() bool {
	return e.Code == codeRateLimitExceeded
}

// transportError is a failure to get any HTTP response.
type transportError struct{ err error }

func (e *transportError) Error() string { return e.err.Error() }
func (e *transportError) Unwrap() error { return e.err }

// parseError builds an Error from a response body. Bodies that are not a Robot error
// document (e.g. a maintenance page) are kept as a truncated message.
func parseError(method, path string, status int, body []byte) *Error {
	e := &Error{Method: method, Path: path, Status: status}

	var doc struct {
		Error struct {
			Code        string   `json:"code"`
			Message     string   `json:"message"`
			Missing     []string `json:"missing"`
			Invalid     []string `json:"invalid"`
			MaxRequests int      `json:"max_requests"`
			MaxRequest  int      `json:"max_request"` // the documented, but not the actual, name
			Interval    int      `json:"interval"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &doc); err == nil && doc.Error.Code != "" {
		d := doc.Error
		e.Code, e.Message = d.Code, d.Message
		e.Missing, e.Invalid = d.Missing, d.Invalid
		e.MaxRequests, e.Interval = max(d.MaxRequests, d.MaxRequest), d.Interval
		return e
	}

	e.Message = truncate(strings.TrimSpace(string(body)), maxErrorBodyLen)
	if e.Message == "" {
		e.Message = http.StatusText(status)
	}
	return e
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
