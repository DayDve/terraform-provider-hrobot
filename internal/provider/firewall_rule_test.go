// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

func TestFirewallRulesFromAPIKeepTheFormOfAddresses(t *testing.T) {
	prior := []firewallRule{{SrcIP: types.StringValue("203.0.113.5"), DstIP: types.StringValue("198.51.100.0/24")}}
	got := firewallRulesFromAPI([]client.FirewallRule{{SrcIP: "203.0.113.5/32", DstIP: "198.51.100.0/25", Action: "accept"}}, prior)
	if got[0].SrcIP.ValueString() != "203.0.113.5" || got[0].DstIP.ValueString() != "198.51.100.0/25" || !got[0].Name.IsNull() {
		t.Errorf("firewallRulesFromAPI() = %+v; want the configured form of the same subnet only, and no name", got[0])
	}
}

func TestFilters(t *testing.T) {
	all := client.FirewallRule{Name: "Allow all", Action: "accept"}
	for _, tt := range []struct {
		name string
		fw   client.Firewall
		want bool
	}{
		{"disabled", client.Firewall{Status: client.FirewallDisabled}, false},
		{"active without rules", client.Firewall{Status: client.FirewallActive}, true},
		{"active without output rules", client.Firewall{Status: client.FirewallActive, Rules: client.FirewallRules{Input: []client.FirewallRule{all}}}, true},
		{"accept all", client.Firewall{Status: client.FirewallActive, Rules: client.FirewallRules{Input: []client.FirewallRule{all, all}, Output: []client.FirewallRule{all}}}, false},
		{"ipv6", client.Firewall{FilterIPv6: true}, true},
		{"discard", client.Firewall{Rules: client.FirewallRules{Output: []client.FirewallRule{{Action: "discard"}}}}, true},
		{"disabled port", client.Firewall{Status: client.FirewallDisabled, Rules: client.FirewallRules{Input: []client.FirewallRule{{DstPort: "22", Action: "accept"}}}}, true},
	} {
		if got := filters(&tt.fw); got != tt.want {
			t.Errorf("filters(%s) = %v, want %v", tt.name, got, tt.want)
		}
	}
}
