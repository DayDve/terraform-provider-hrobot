// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"maps"
	"net/http"
	"testing"
)

func TestLastInstallation(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/boot/1/linux/last":
			respond(http.StatusNotFound, `{"error":{"status":404,"code":"NOT_FOUND","message":"Not found"}}`)(w, r)
		case "/boot/2/linux/last":
			respond(http.StatusOK, `{"linux":{"server_number":2,"dist":"Debian 13 base","active":false,"host_key":[
				{"key":{"fingerprint":"abc","type":"ED25519","size":256}},
				{"key":{"fingerprint":"def","type":"RSA","size":3072}}]}}`)(w, r)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})

	if i, err := c.LastInstallation(t.Context(), 1); i != nil || err != nil {
		t.Errorf("LastInstallation(1) = %+v, %v; want none", i, err)
	}
	i, err := c.LastInstallation(t.Context(), 2)
	if err != nil || i.Dist != "Debian 13 base" || i.Active ||
		!maps.Equal(i.HostKeys, map[string]string{"ED25519": "abc", "RSA": "def"}) {
		t.Errorf("LastInstallation(2) = %+v, %v", i, err)
	}
}
