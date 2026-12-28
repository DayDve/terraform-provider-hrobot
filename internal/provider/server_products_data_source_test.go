// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/DayDve/terraform-provider-hrobot/internal/fake"
)

const serverProductsConfig = `
data "hrobot_server_products" "all" {}
`

func TestAccServerProductsDataSource(t *testing.T) {
	products := fake.WithProducts(
		fake.Product{
			ID: "AX42-1", Name: "Dedicated Server AX42-1", Description: []string{"64 GB RAM", "2 x 512 GB NVMe"}, Traffic: "unlimited",
			Dists: []string{"Rescue system", "Debian 13 base"}, Locations: []string{"FSN1", "HEL1"},
			Addons: []fake.Addon{{ID: "primary_ipv4", Name: "Primary IPv4", Max: 1}},
		},
		fake.Product{ID: "AX42-2", Name: "Dedicated Server AX42-2"},
	)
	strs := func(values ...string) knownvalue.Check {
		checks := make([]knownvalue.Check, len(values))
		for i, v := range values {
			checks[i] = knownvalue.StringExact(v)
		}
		return knownvalue.ListExact(checks)
	}
	want := knownvalue.ObjectExact(map[string]knownvalue.Check{
		"name":        knownvalue.StringExact("Dedicated Server AX42-1"),
		"description": strs("64 GB RAM", "2 x 512 GB NVMe"),
		"traffic":     knownvalue.StringExact("unlimited"),
		"dists":       strs("Rescue system", "Debian 13 base"),
		"locations":   strs("FSN1", "HEL1"),
		"addons": knownvalue.ListExact([]knownvalue.Check{knownvalue.ObjectExact(map[string]knownvalue.Check{
			"id":   knownvalue.StringExact("primary_ipv4"),
			"name": knownvalue.StringExact("Primary IPv4"),
			"min":  knownvalue.Int64Exact(0),
			"max":  knownvalue.Int64Exact(1),
		})}),
	})

	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{{
			Config: provider + serverProductsConfig,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.hrobot_server_products.all", tfjsonpath.New("products"), knownvalue.MapSizeExact(2)),
				statecheck.ExpectKnownValue("data.hrobot_server_products.all", tfjsonpath.New("products").AtMapKey("AX42-1"), want),
			},
		}}}
	}, products)
}

// The real catalog changes: only check that it is read and matches the spec.
func TestAccServerProductsDataSourceReads(t *testing.T) {
	t.Run("robot", func(t *testing.T) {
		skipUnlessRobot(t, false)
		orderableProducts(t, robotClient(t))
		testAccRobot(t, func(_ *testing.T, provider string) resource.TestCase {
			return resource.TestCase{Steps: []resource.TestStep{{
				Config: provider + serverProductsConfig,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.hrobot_server_products.all", tfjsonpath.New("products"), knownvalue.NotNull()),
				},
			}}}
		})
	})
}
