// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"net/http"
	"reflect"
	"strings"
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
	if fw, err := c.WaitFirewall(ctx, 1); err != nil || !reflect.DeepEqual(fw, want) {
		t.Errorf("WaitFirewall() = %+v, %v; want %+v, without the outgoing rule Robot set up", fw, err, want)
	}
	if err := c.ClearFirewall(ctx, 1); err != nil {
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

// TestFirewallKeepsADirectionLeftOut posts no outgoing rules, which the client never does:
// Robot keeps the ones it has.
func TestFirewallKeepsADirectionLeftOut(t *testing.T) {
	endpoint := Start(t, WithServers(Server{Number: 1}))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint+"/firewall/1",
		strings.NewReader("status=active&whitelist_hos=true&rules[input][0][action]=discard"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(Username, Password)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Errorf("POST status = %d, want 202", resp.StatusCode)
	}
	kept := []client.FirewallRule{{Name: "Allow all", Action: "accept"}}
	if fw, err := clientOf(endpoint).WaitFirewall(t.Context(), 1); err != nil ||
		len(fw.Rules.Input) != 1 || !reflect.DeepEqual(fw.Rules.Output, kept) {
		t.Errorf("WaitFirewall() = %+v, %v; want one incoming rule and the outgoing rule kept", fw, err)
	}
}
