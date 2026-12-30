// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
	"github.com/DayDve/terraform-provider-hrobot/internal/fake"
)

const firewallAddr = "hrobot_firewall.app"

func firewallConfig(provider, body string) string {
	return provider + `
resource "hrobot_firewall" "app" {
  server_number = 1
  ` + body + `
}
`
}

func expectFirewall(path tfjsonpath.Path, value knownvalue.Check) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(firewallAddr, path, value)
}

func TestAccFirewall(t *testing.T) {
	t.Parallel()
	provider, robot := fakeAccount(t, fake.WithServers(fake.Server{Number: 1}))
	ssh := `input = [
    { name = "ssh", ip_version = "ipv4", src_ip = "203.0.113.0/24", protocol = "tcp", dst_port = "22", action = "accept" },
    { name = "replies", ip_version = "ipv4", protocol = "tcp", dst_port = "32768-65535", tcp_flags = "ack", action = "accept" },
  ]
  output = [{ name = "all", action = "accept" }]`
	resource.UnitTest(t, withProvider(resource.TestCase{
		Steps: []resource.TestStep{
			{ // replaces what Robot set up
				Config: firewallConfig(provider, ssh),
				ConfigStateChecks: []statecheck.StateCheck{
					expectFirewall(tfjsonpath.New("status"), knownvalue.StringExact("active")),
					expectFirewall(tfjsonpath.New("hetzner_services"), knownvalue.Bool(true)),
					expectFirewall(tfjsonpath.New("input"), knownvalue.ListSizeExact(2)),
					expectFirewall(tfjsonpath.New("input").AtSliceIndex(1).AtMapKey("src_ip"), knownvalue.Null()),
				},
			},
			{ // clears the outgoing rules
				Config:            firewallConfig(provider, `input = [{ name = "ssh", ip_version = "ipv4", protocol = "tcp", dst_port = "22", action = "accept" }]`),
				ConfigStateChecks: []statecheck.StateCheck{expectFirewall(tfjsonpath.New("output"), knownvalue.ListSizeExact(0))},
			},
			{
				Config:            firewallConfig(provider, `status = "disabled"`),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(firewallAddr, plancheck.ResourceActionUpdate)}},
				ConfigStateChecks: []statecheck.StateCheck{expectFirewall(tfjsonpath.New("input"), knownvalue.ListSizeExact(0))},
			},
			{
				Config: firewallConfig(provider, ssh),
			},
			{
				Config:          firewallConfig(provider, ssh),
				ResourceName:    firewallAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportStateId:   "1",
			},
		},
		CheckDestroy: func(*terraform.State) error {
			fw, err := robot.Firewall(t.Context(), 1)
			if err == nil && (fw.Status != client.FirewallDisabled || filters(&fw)) {
				t.Errorf("firewall once destroyed: %+v, want it disabled without rules", fw)
			}
			return err
		},
	}, allowAll))
}

func TestAccFirewallSetUpOutside(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config:      firewallConfig(provider, ""),
				ExpectError: regexp.MustCompile(`The firewall of server 1 filters traffic`),
			},
			{
				Config: firewallConfig(provider, "") + `
import {
  to = hrobot_firewall.app
  id = "1"
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(firewallAddr, plancheck.ResourceActionUpdate),
				}},
			},
		}}
	}, fake.WithServers(fake.Server{Number: 1, Firewall: &fake.Firewall{
		Status: "active", Input: []fake.FirewallRule{{Name: "web", IPVersion: "ipv4", DstPort: "443", Protocol: "tcp", Action: "accept"}},
	}}))
}

// TestAccFirewallServerGone checks that a firewall leaves the state with its server, and that
// destroying it then succeeds.
func TestAccFirewallServerGone(t *testing.T) {
	t.Parallel()
	provider, robot := fakeAccount(t, fake.WithServers(fake.Server{Number: 1}))
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{Config: firewallConfig(provider, "")},
		{
			PreConfig: func() {
				if err := robot.CancelServer(t.Context(), 1, "now", false); err != nil {
					t.Fatal(err)
				}
			},
			Config:             firewallConfig(provider, ""),
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		},
	}}, allowAll))
}

func TestAccFirewallRuleLimits(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		step := func(rule, want string) resource.TestStep {
			return resource.TestStep{
				Config:      firewallConfig(provider, "input = ["+rule+"]"),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(want),
			}
		}
		return resource.TestCase{Steps: []resource.TestStep{
			step(`{ src_ip = "203.0.113.1", action = "accept" }`, `Address without IPv4`),
			step(`{ ip_version = "ipv6", dst_ip = "203.0.113.1", action = "accept" }`, `Address without IPv4`),
			step(`{ ip_version = "ipv4", src_ip = "2001:db8::1", action = "accept" }`, `Invalid address`),
			step(`{ ip_version = "ipv4", dst_ip = "203.0.113.5/24", action = "accept" }`, `host\s+bits`),
			step(`{ protocol = "tcp", action = "accept" }`, `Protocol without IP version`),
			step(`{ ip_version = "ipv6", protocol = "icmp", action = "discard" }`, `ICMPv6 not filtered`),
			step(`{ ip_version = "ipv4", protocol = "udp", tcp_flags = "syn", action = "accept" }`, `TCP flags without TCP`),
			step(`{ ip_version = "ipv4", protocol = "tcp", tcp_flags = "syn+ack", action = "accept" }`, `TCP flags combined`),
			step(`{ dst_port = "80-", action = "accept" }`, `ports or port ranges`),
			step(`{ ip_version = "ipv4", protocol = "icmp", dst_port = "80", action = "accept" }`, `Port without TCP or UDP`),
			{
				Config:      firewallConfig(provider, `input = [`+strings.Repeat(`{ action = "accept" },`, 11)+`]`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`at most 10`),
			},
		}}
	}, fake.WithServers(fake.Server{Number: 1}))
}
