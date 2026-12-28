// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"io"
	"net/http"
	"testing"
)

func TestRDNSRequests(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.Path != "/rdns/2001:db8::1" || string(body) != "ptr=app.example.com" {
			t.Errorf("request = %s %s %s", r.Method, r.URL.Path, body)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"rdns":{"ip":"2001:db8::1","ptr":"app.example.com"}}`)
	})
	if got, err := c.SetRDNS(t.Context(), "2001:db8::1", "app.example.com"); err != nil || got.PTR != "app.example.com" {
		t.Errorf("SetRDNS() = %+v, %v", got, err)
	}
}
