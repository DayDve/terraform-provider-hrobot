// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"reflect"
	"testing"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

func TestFirewalls(t *testing.T) {
	ctx := t.Context()
	c := newClient(t, WithServers(Server{Number: 1, IPv6Net: "2001:db8:1::"}))
	all := client.FirewallRule{Name: "Allow all", Action: "accept"}
	robot := client.Firewall{Status: client.FirewallActive, HetznerServices: true, Rules: client.FirewallRules{
		Input: []client.FirewallRule{all, all}, Output: []client.FirewallRule{all},
	}}
	if fw, err := c.Firewall(ctx, 1); err != nil || !reflect.DeepEqual(fw, robot) {
		t.Fatalf("Firewall() = %+v, %v; want what Robot sets up", fw, err)
	}

	want := client.Firewall{Status: client.FirewallActive, FilterIPv6: true, Rules: client.FirewallRules{
		Input: []client.FirewallRule{{Name: "ssh", IPVersion: "ipv4", SrcIP: "203.0.113.0/24", DstPort: "22",
			Protocol: "tcp", TCPFlags: "syn", Action: "accept"}},
		Output: []client.FirewallRule{},
	}}
	if err := c.SetFirewall(ctx, 1, &want); err != nil {
		t.Fatal(err)
	}
	if fw, err := c.Firewall(ctx, 1); err != nil || fw.Status != client.FirewallInProcess {
		t.Errorf("Firewall() right after the change = %+v, %v; want it in process", fw, err)
	}
	if err := c.ClearFirewall(ctx, 1); err != nil { // waits until the change is applied
		t.Fatal(err)
	}
	if fw, err := c.WaitFirewall(ctx, 1); err != nil || fw.Status != client.FirewallActive || fw.Rules.Input != nil {
		t.Errorf("WaitFirewall() once cleared = %+v, %v; want it still active, without rules", fw, err)
	}

	want.Status = client.FirewallDisabled
	if err := c.SetFirewall(ctx, 1, &want); err != nil {
		t.Fatal(err)
	}
	if fw, err := c.WaitFirewall(ctx, 1); err != nil || !reflect.DeepEqual(fw, want) {
		t.Errorf("WaitFirewall() = %+v, %v; want %+v", fw, err, want)
	}
}
