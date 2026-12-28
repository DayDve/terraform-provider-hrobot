// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"
)

type item struct {
	Name string `json:"name"`
}

// newTestClient returns a client talking to handler, with millisecond retry delays.
func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := New(Config{Endpoint: srv.URL + "/", Username: "user", Password: "secret", Version: "test"})
	c.retry = retryPolicy{baseDelay: time.Millisecond, maxDelay: 2 * time.Millisecond, maxWait: 20 * time.Millisecond}
	return c
}

// respond returns a handler that answers every request with status and body.
func respond(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestGetUnwrapsEnvelope(t *testing.T) {
	c := newTestClient(t, respond(200, `{"key":{"name":"k1"}}`))
	got, err := get[item](context.Background(), c, "/key/fp", "key")
	if err != nil || got.Name != "k1" {
		t.Fatalf("get() = %+v, %v", got, err)
	}
}

func TestGetBareObject(t *testing.T) {
	c := newTestClient(t, respond(200, `{"name":"vs"}`))
	got, err := get[item](context.Background(), c, "/vswitch/1", "")
	if err != nil || got.Name != "vs" {
		t.Fatalf("get() = %+v, %v", got, err)
	}
}

func TestGetMissingEnvelopeKey(t *testing.T) {
	c := newTestClient(t, respond(200, `{"other":{}}`))
	if _, err := get[item](context.Background(), c, "/key/fp", "key"); err == nil {
		t.Fatal("get() succeeded on a response without the envelope key")
	}
}

func TestListMissingEnvelopeKey(t *testing.T) {
	c := newTestClient(t, respond(200, `[{"key":{"name":"a"}},{"other":{}}]`))
	if _, err := list[item](context.Background(), c, "/key", "key"); err == nil {
		t.Fatal("list() succeeded on an item without the envelope key")
	}
}

func TestGetReturnsAPIError(t *testing.T) {
	c := newTestClient(t, respond(404, `{"error":{"status":404,"code":"NOT_FOUND","message":"Key not found"}}`))
	_, err := get[item](context.Background(), c, "/key/fp", "key")
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Code != "NOT_FOUND" || apiErr.Method != http.MethodGet || apiErr.Path != "/key/fp" {
		t.Fatalf("get() error = %v, want NOT_FOUND for GET /key/fp", err)
	}
}

func TestList(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		key    string
		want   []item
	}{
		{"wrapped", 200, `[{"key":{"name":"a"}},{"key":{"name":"b"}}]`, "key", []item{{"a"}, {"b"}}},
		{"bare", 200, `[{"name":"a"}]`, "", []item{{"a"}}},
		{"empty collection is 404", 404, `{"error":{"status":404,"code":"NOT_FOUND","message":"No keys found"}}`, "key", []item{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestClient(t, respond(tt.status, tt.body))
			got, err := list[item](context.Background(), c, "/key", tt.key)
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("list() = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

func TestCallSendsForm(t *testing.T) {
	var got *http.Request
	var form url.Values
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = r
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		form = r.PostForm
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"key":{"name":"k1"}}`)
	})

	sent := url.Values{"name": {"k1"}, "authorized_key[]": {"a", "b"}}
	if _, err := call[item](context.Background(), c, http.MethodPost, "/key", sent, "key"); err != nil {
		t.Fatalf("call() error = %v", err)
	}

	user, pass, ok := got.BasicAuth()
	if !ok || user != "user" || pass != "secret" {
		t.Errorf("basic auth = %q/%q/%v", user, pass, ok)
	}
	if ua := got.Header.Get("User-Agent"); ua != "terraform-provider-hrobot/test" {
		t.Errorf("User-Agent = %q", ua)
	}
	if ct := got.Header.Get("Content-Type"); ct != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q", ct)
	}
	if got.URL.Path != "/key" {
		t.Errorf("path = %q, want /key (no double slash)", got.URL.Path)
	}
	if !reflect.DeepEqual(form, sent) {
		t.Errorf("form = %v, want %v", form, sent)
	}
}

func TestExecIgnoresEmptyBody(t *testing.T) {
	var method string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		w.WriteHeader(http.StatusOK)
	})
	if err := exec(context.Background(), c, http.MethodDelete, "/key/fp", nil); err != nil || method != http.MethodDelete {
		t.Fatalf("exec() = %v, method %q", err, method)
	}
}

func TestDecodeError(t *testing.T) {
	c := newTestClient(t, respond(200, `not json`))
	if _, err := get[item](context.Background(), c, "/key/fp", "key"); err == nil {
		t.Fatal("get() succeeded on a malformed body")
	}
}
