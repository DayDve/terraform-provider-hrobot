// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestServersAreListedOnce(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/server" {
			t.Errorf("request = %s %s, want GET /server", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `[
			{"server":{"server_number":1,"server_name":"a","server_ip":null,"ip":null,"subnet":null}},
			{"server":{"server_number":2,"server_name":"b","server_ip":"192.0.2.1","subnet":[{"ip":"2001:db8::","mask":"64"}]}}
		]`)
	})

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := c.Servers(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	got, err := c.Server(t.Context(), 2)
	if err != nil || got == nil || got.Name != "b" || *got.IPv4 != "192.0.2.1" || got.Subnets[0].Mask != "64" {
		t.Errorf("Server(2) = %+v, %v", got, err)
	}
	if got, err := c.Server(t.Context(), 3); got != nil || err != nil {
		t.Errorf("Server(3) = %+v, %v; want nil, nil", got, err)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("GET /server sent %d times, want 1", n)
	}
}

func TestServersEmptyAccountIsCached(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		respond(http.StatusNotFound, `{"error":{"status":404,"code":"SERVER_NOT_FOUND","message":"No server found"}}`)(w, nil)
	})
	for range 2 {
		if servers, err := c.Servers(t.Context()); err != nil || len(servers) != 0 {
			t.Fatalf("Servers() = %v, %v; want none", servers, err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("GET /server sent %d times, want 1", n)
	}
}

func TestServersErrorIsNotCached(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			respond(http.StatusInternalServerError, `{"error":{"status":500,"code":"INTERNAL_ERROR","message":"boom"}}`)(w, nil)
			return
		}
		_, _ = io.WriteString(w, `[{"server":{"server_number":1}}]`)
	})
	if _, err := c.Servers(t.Context()); err == nil {
		t.Fatal("Servers() succeeded on a 500")
	}
	if servers, err := c.Servers(t.Context()); err != nil || len(servers) != 1 {
		t.Errorf("Servers() after an error = %v, %v; want a fresh list", servers, err)
	}
}

func TestServerChangesDropTheCache(t *testing.T) {
	var lists atomic.Int32
	var forms []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		if r.Method == http.MethodPost {
			forms = append(forms, r.PostForm.Encode())
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /server":
			lists.Add(1)
			respond(http.StatusOK, `[{"server":{"server_number":1,"server_name":"a"}}]`)(w, r)
		case "POST /server/1":
			respond(http.StatusOK, `{"server":{"server_number":1,"server_name":"b"}}`)(w, r)
		case "POST /server/1/cancellation", "POST /ip/192.0.2.1/cancellation":
			respond(http.StatusOK, `{"cancellation":{"cancelled":true}}`)(w, r)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	ctx := t.Context()
	steps := []func() error{
		func() error { _, err := c.RenameServer(ctx, 1, "b"); return err },
		func() error { return c.CancelServer(ctx, 1, "now", false) },
		func() error { return c.CancelIP(ctx, "192.0.2.1") },
	}
	for i, change := range steps {
		_, before := c.Servers(ctx)
		changed := change()
		_, after := c.Servers(ctx)
		if err := errors.Join(before, changed, after); err != nil {
			t.Fatal(err)
		}
		if n := lists.Load(); n != int32(i+2) {
			t.Errorf("after change %d GET /server sent %d times, want %d", i, n, i+2)
		}
	}
	want := []string{"server_name=b", "cancellation_date=now&reserve_location=false", "cancellation_date=now"}
	if !slices.Equal(forms, want) {
		t.Errorf("forms = %q, want %q", forms, want)
	}
}
