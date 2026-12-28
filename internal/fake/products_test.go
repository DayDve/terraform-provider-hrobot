// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"reflect"
	"testing"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

func TestProducts(t *testing.T) {
	c := newClient(t, WithProducts(Product{
		ID: "AX42-1", Name: "AX42", Description: []string{"64 GB"}, Traffic: "unlimited",
		Dists: []string{"Debian 13 base"}, Locations: []string{"FSN1"},
		Addons: []Addon{{ID: "primary_ipv4", Name: "Primary IPv4", Max: 1}},
	}))

	got, err := c.Products(t.Context())
	want := []client.Product{{
		ID: "AX42-1", Name: "AX42", Description: []string{"64 GB"}, Traffic: "unlimited",
		Dists: []string{"Debian 13 base"}, Locations: []string{"FSN1"},
		Addons: []client.Addon{{ID: "primary_ipv4", Name: "Primary IPv4", Max: 1}},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Products() = %+v, %v; want %+v", got, err, want)
	}
}
