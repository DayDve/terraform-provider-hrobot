// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
	"github.com/DayDve/terraform-provider-hrobot/internal/fake"
)

const auctionAddr = "hrobot_auction_server.app"

var auctionLot = fake.WithAuctionLots(fake.AuctionLot{
	ID: 2345678, Name: "SB", Traffic: "unlimited", Datacenter: "FSN1-DC8",
	Addons: []fake.Addon{{ID: "primary_ipv4", Name: "Primary IPv4", Max: 1}},
})

func auctionConfig(provider, body string) string {
	return orderConfig(provider, "hrobot_auction_server", body)
}

func expectAuction(attr string, value knownvalue.Check) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(auctionAddr, tfjsonpath.New(attr), value)
}

func TestAccAuctionServer(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: auctionConfig(provider, `product_id = 2345678
  dist = "Windows"`),
				ExpectError: regexp.MustCompile(`(?s)Image not offered.*The standard products offer: Debian 13 base, Ubuntu 24.04 LTS base`),
			},
			{ // a lot missing from the auction only warns, and the order fails
				Config:      auctionConfig(provider, `product_id = 1`),
				ExpectError: regexp.MustCompile(`Failed to order server`),
			},
			{
				Config: auctionConfig(provider, `product_id = 2345678
  addons = ["primary_ipv4"]
  dist = "Debian 13 base"`),
				ConfigStateChecks: []statecheck.StateCheck{
					expectAuction("product", knownvalue.StringExact("Server Auction")),
					expectAuction("datacenter", knownvalue.StringExact("FSN1-DC8")),
					expectAuction("ipv4_address", knownvalue.NotNull()),
					expectAuction("dist", knownvalue.StringExact("Debian 13 base")),
					expectAuction("boot", knownvalue.StringExact("normal")),
					expectAuction("host_key_fingerprints", knownvalue.MapSizeExact(3)),
				},
			},
			{ // the lot is bought: a change is ignored
				Config: auctionConfig(provider, `product_id = 7
  addons = ["primary_ipv4"]
  dist = "Debian 13 base"`),
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				ConfigStateChecks: []statecheck.StateCheck{expectAuction("product_id", knownvalue.Int64Exact(2345678))},
			},
			{ // nor planned as a change while unknown
				Config: auctionConfig(provider, `product_id = terraform_data.lot.output
  addons = ["primary_ipv4"]
  dist = "Debian 13 base"`) + `
resource "terraform_data" "lot" {
  input            = 7
  triggers_replace = [timestamp()]
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectKnownValue(auctionAddr, tfjsonpath.New("product_id"), knownvalue.Int64Exact(2345678)),
				}},
				ExpectNonEmptyPlan: true,
				ConfigStateChecks:  []statecheck.StateCheck{expectAuction("product_id", knownvalue.Int64Exact(2345678))},
			},
			{Config: provider + noServers},
		}}
	}, ax42Product, auctionLot)
}

func TestAccAuctionServerImport(t *testing.T) {
	importAuction := func(provider string, number string) string {
		return auctionConfig(provider, `product_id = 42`) + `
import {
  to = hrobot_auction_server.app
  id = "` + number + `"
}
`
	}
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config:      importAuction(provider, "1"),
				ExpectError: regexp.MustCompile(`Server 1 is a AX42, not a server of the auction`),
			},
			{
				Config:      importConfig(provider, 5, ""),
				ExpectError: regexp.MustCompile(`Server 5 was bought in the server auction`),
			},
			{
				Config: importAuction(provider, "5"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{ // records the lot
					plancheck.ExpectResourceAction(auctionAddr, plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{expectAuction("product_id", knownvalue.Int64Exact(42))},
			},
			{
				Config: provider + `
removed {
  from = hrobot_auction_server.app
  lifecycle {
    destroy = false
  }
}
`,
			},
		}}
	}, existingServers, fake.WithServers(fake.Server{
		Number: 5, Product: "Server Auction", DC: "FSN1-DC8", Status: "ready", IPv6Net: "2001:db8:5::",
	}))
}

// TestAccAuctionServerInstallationFails checks that an image create cannot install leaves the
// bought server in state, with its installation outstanding.
func TestAccAuctionServerInstallationFails(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{ // the next plan installs, and finds no hardware reset
				Config: auctionConfig(provider, `product_id = 2345678
  dist = "Debian 13 base"`),
				ExpectError: regexp.MustCompile(`Server 1000 offers no hardware reset`),
			},
			{
				Config: auctionConfig(provider, `product_id = 2345678`),
				ConfigStateChecks: []statecheck.StateCheck{
					expectAuction("server_number", knownvalue.Int64Exact(1000)),
					expectAuction("dist", knownvalue.Null()),
					expectAuction("boot", knownvalue.StringExact("rescue")),
				},
			},
			{Config: provider + noServers},
		}}
	}, ax42Product, fake.WithAuctionLots(fake.AuctionLot{ID: 2345678, Datacenter: "FSN1-DC8", ResetTypes: []string{"man"}}))
}

// TestAccAuctionTestOrder sends a test order for a lot of the auction to the real API, see
// TestAccServerTestOrder.
func TestAccAuctionTestOrder(t *testing.T) {
	testRobot(t, true, func(t *testing.T, c *client.Client) {
		orderableProducts(t, c) // skips while ordering is disabled
		lots, err := c.AuctionLots(t.Context())
		if err != nil || len(lots) == 0 {
			t.Fatalf("AuctionLots() = %d lots, %v", len(lots), err)
		}
		lot := lots[0]
		sendTestOrder(t, c, client.Order{Kind: client.AuctionOrder, ProductID: string(lot.ID)}, lot.Addons)
	})
}
