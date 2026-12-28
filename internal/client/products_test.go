// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"net/http"
	"reflect"
	"slices"
	"testing"
)

func TestProducts(t *testing.T) {
	handler, sent := recordPaths(func(path string) (status int, body string) {
		if path == "/key" {
			return http.StatusNotFound, `{"error":{"status":404,"code":"NOT_FOUND","message":"No keys found"}}`
		}
		return http.StatusOK, `[{"product":{"id":"AX42-1","name":"AX42","description":["64 GB"],"traffic":"unlimited",
			"dist":["Debian 13 base"],"location":["FSN1"],"orderable_addons":[{"id":"primary_ipv4","name":"Primary IPv4","min":0,"max":1}],
			"prices":[],"arch":[64],"lang":["en"]}}]`
	})
	c := newTestClient(t, handler)

	got, err := c.Products(t.Context())
	want := []Product{{
		ID: "AX42-1", Name: "AX42", Description: []string{"64 GB"}, Traffic: "unlimited",
		Dists: []string{"Debian 13 base"}, Locations: []string{"FSN1"},
		Addons: []Addon{{ID: "primary_ipv4", Name: "Primary IPv4", Min: 0, Max: 1}},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Products() = %+v, %v; want %+v", got, err, want)
	}
	if paths := sent(); !slices.Equal(paths, []string{"/key", "/order/server/product"}) {
		t.Errorf("sent %v, want the credentials proven first", paths)
	}
}
