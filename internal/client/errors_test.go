// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseError(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		want    Error
		wantMsg string
	}{
		{
			name:    "robot error",
			status:  404,
			body:    `{"error":{"status":404,"code":"NOT_FOUND","message":"Key not found"}}`,
			want:    Error{Status: 404, Code: "NOT_FOUND", Message: "Key not found"},
			wantMsg: "GET /key/x: 404 NOT_FOUND: Key not found",
		},
		{
			name:   "invalid input",
			status: 400,
			body:   `{"error":{"status":400,"code":"INVALID_INPUT","message":"invalid input","missing":["minute","hour"],"invalid":null}}`,
			want: Error{Status: 400, Code: "INVALID_INPUT", Message: "invalid input",
				Missing: []string{"minute", "hour"}},
			wantMsg: "GET /key/x: 400 INVALID_INPUT: invalid input; missing: minute, hour",
		},
		{
			name:   "rate limit, actual field name",
			status: 403,
			body:   `{"error":{"status":403,"code":"RATE_LIMIT_EXCEEDED","max_requests":200,"interval":3600,"message":"rate limit exceeded"}}`,
			want: Error{Status: 403, Code: "RATE_LIMIT_EXCEEDED", Message: "rate limit exceeded",
				MaxRequests: 200, Interval: 3600},
			wantMsg: "GET /key/x: 403 RATE_LIMIT_EXCEEDED: rate limit exceeded (limit: 200 requests per 3600 s)",
		},
		{
			name:   "rate limit, documented field name",
			status: 403,
			body:   `{"error":{"status":403,"code":"RATE_LIMIT_EXCEEDED","max_request":50,"interval":3600,"message":"rate limit exceeded"}}`,
			want: Error{Status: 403, Code: "RATE_LIMIT_EXCEEDED", Message: "rate limit exceeded",
				MaxRequests: 50, Interval: 3600},
		},
		{
			name:    "non-json body is truncated",
			status:  503,
			body:    "<html>" + strings.Repeat("x", 300) + "</html>",
			want:    Error{Status: 503, Message: "<html>" + strings.Repeat("x", 194) + "…"},
			wantMsg: "GET /key/x: 503: <html>",
		},
		{
			name:    "empty body",
			status:  401,
			want:    Error{Status: 401, Message: "Unauthorized"},
			wantMsg: "GET /key/x: 401: Unauthorized (check the webservice credentials",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseError("GET", "/key/x", tt.status, []byte(tt.body))
			tt.want.Method, tt.want.Path = "GET", "/key/x"
			if fmt.Sprintf("%+v", *got) != fmt.Sprintf("%+v", tt.want) {
				t.Errorf("parseError() = %+v, want %+v", *got, tt.want)
			}
			if !strings.HasPrefix(got.Error(), tt.wantMsg) {
				t.Errorf("Error() = %q, want prefix %q", got.Error(), tt.wantMsg)
			}
		})
	}
}

func TestIsNotFound(t *testing.T) {
	notFound := fmt.Errorf("wrapped: %w", &Error{Status: 404})
	if !IsNotFound(notFound) {
		t.Error("IsNotFound(wrapped 404) = false")
	}
	if IsNotFound(&Error{Status: 403}) || IsNotFound(fmt.Errorf("plain")) {
		t.Error("IsNotFound() = true for a non-404 error")
	}
}

func TestIsAPIError(t *testing.T) {
	if !IsAPIError(fmt.Errorf("wrapped: %w", &Error{Status: 409})) {
		t.Error("IsAPIError(wrapped API error) = false")
	}
	if IsAPIError(fmt.Errorf("wrapped: %w", &transportError{fmt.Errorf("EOF")})) {
		t.Error("IsAPIError(transport error) = true")
	}
}
