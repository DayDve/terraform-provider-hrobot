// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/DayDve/terraform-provider-hrobot/internal/fake"
)

func TestAccServerDataSources(t *testing.T) {
	ip := "192.0.2.1"
	servers := fake.WithServers(
		fake.Server{
			Number: 222, Name: "app", Product: "AX42", DC: "FSN1-DC14", Status: "ready",
			IPv4: &ip, IPv6Net: "2001:db8:1::", IPs: []string{ip},
			Subnets: []fake.Subnet{{IP: "2001:db8:1::", Mask: "64"}},
		},
		fake.Server{ // IPv6 only: Robot sends null IPv4, IPs and subnets
			Number: 111, Name: "db", Product: "Server Auction", DC: "HEL1-DC2", Status: "in process",
			IPv6Net: "2001:db8:2::", Cancelled: true,
		},
	)
	app := knownvalue.ObjectExact(map[string]knownvalue.Check{
		"server_number": knownvalue.Int64Exact(222),
		"name":          knownvalue.StringExact("app"),
		"product":       knownvalue.StringExact("AX42"),
		"datacenter":    knownvalue.StringExact("FSN1-DC14"),
		"ipv4_address":  knownvalue.StringExact(ip),
		"ipv6_network":  knownvalue.StringExact("2001:db8:1::"),
		"ips":           knownvalue.ListExact([]knownvalue.Check{knownvalue.StringExact(ip)}),
		"subnets": knownvalue.ListExact([]knownvalue.Check{knownvalue.ObjectExact(map[string]knownvalue.Check{
			"ip":   knownvalue.StringExact("2001:db8:1::"),
			"mask": knownvalue.StringExact("64"),
		})}),
		"status":    knownvalue.StringExact("ready"),
		"cancelled": knownvalue.Bool(false),
	})
	db := knownvalue.ObjectExact(map[string]knownvalue.Check{
		"server_number": knownvalue.Int64Exact(111),
		"name":          knownvalue.StringExact("db"),
		"product":       knownvalue.StringExact("Server Auction"),
		"datacenter":    knownvalue.StringExact("HEL1-DC2"),
		"ipv4_address":  knownvalue.Null(),
		"ipv6_network":  knownvalue.StringExact("2001:db8:2::"),
		"ips":           knownvalue.ListSizeExact(0),
		"subnets":       knownvalue.ListSizeExact(0),
		"status":        knownvalue.StringExact("in process"),
		"cancelled":     knownvalue.Bool(true),
	})

	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{{
			Config: provider + `
data "hrobot_server" "app" {
  server_number = 222
}

data "hrobot_servers" "all" {}
`,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.hrobot_server.app", tfjsonpath.Path{}, app),
				statecheck.ExpectKnownValue("data.hrobot_servers.all", tfjsonpath.New("servers"),
					knownvalue.ListExact([]knownvalue.Check{db, app})),
			},
		}}}
	}, servers)
}

func TestAccServerDataSourceNotFound(t *testing.T) {
	testAccReadOnly(t, func(_ *testing.T, provider string) resource.TestCase {
		list := provider + `
data "hrobot_servers" "all" {}
`
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: list,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.hrobot_servers.all", tfjsonpath.New("servers"), knownvalue.NotNull()),
				},
			},
			{
				// Server numbers have six digits and more: 1 never exists.
				Config: list + `
data "hrobot_server" "missing" {
  server_number = 1
}
`,
				ExpectError: regexp.MustCompile(`Robot has no server 1`),
			},
		}}
	})
}
