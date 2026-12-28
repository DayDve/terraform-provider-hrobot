// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"testing"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

func TestRDNS(t *testing.T) {
	ctx := t.Context()
	ip := "192.0.2.10"
	c := newClient(t, WithServers(Server{Number: 1, IPv4: &ip, IPv6Net: "2001:db8:1::"}, Server{Number: 2}))
	hetzner := client.RDNS{IP: ip, PTR: "static.10.2.0.192.clients.your-server.de"}
	if got, err := c.RDNS(ctx, ip); err != nil || got != hetzner {
		t.Fatalf("RDNS() = %+v, %v; want the entry Hetzner sets up", got, err)
	}
	if _, err := c.RDNS(ctx, "2001:db8:1::1"); !client.IsNotFound(err) {
		t.Errorf("RDNS() of an IPv6 address never set = %v, want 404", err)
	}
	if _, err := c.SetRDNS(ctx, "2001:db8:2::1", "app.example.com"); !client.IsNotFound(err) {
		t.Errorf("SetRDNS() of an address of no server = %v, want 404", err)
	}

	want := client.RDNS{IP: "2001:db8:1::1", PTR: "app.example.com"}
	if got, err := c.SetRDNS(ctx, "2001:db8:1:0::1", want.PTR); err != nil || got != want {
		t.Errorf("SetRDNS() = %+v, %v; want %+v", got, err, want)
	}
	if got, err := c.RDNS(ctx, want.IP); err != nil || got != want {
		t.Errorf("RDNS() = %+v, %v; want %+v", got, err, want)
	}

	for _, a := range []string{ip, want.IP} {
		if err := c.DeleteRDNS(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range []string{ip, want.IP} {
		if _, err := c.RDNS(ctx, a); !client.IsNotFound(err) {
			t.Errorf("RDNS(%s) once deleted = %v, want 404", a, err)
		}
	}
}
