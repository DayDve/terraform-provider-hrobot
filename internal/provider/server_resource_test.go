package provider

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
	"github.com/DayDve/terraform-provider-hrobot/internal/fake"
)

const serverAddr = "hrobot_server.app"

var ax42Product = fake.WithProducts(fake.Product{
	ID: "AX42-1", Name: "Dedicated Server AX42-1", Locations: []string{"FSN1", "HEL1"},
	Addons: []fake.Addon{{ID: "primary_ipv4", Name: "Primary IPv4", Max: 1}},
})

// noServers is a configuration whose apply cancels managed servers, and whose
// next refresh shows what is left.
const noServers = `
data "hrobot_servers" "all" {}
`

// forgetServer stops managing the server without cancelling it.
const forgetServer = `
removed {
  from = hrobot_server.app
  lifecycle {
    destroy = false
  }
}
`

func expectServer(attr string, value knownvalue.Check) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New(attr), value)
}

func expectAction(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(serverAddr, action)}}
}

func TestAccServerResource(t *testing.T) {
	config := func(provider, body string) string {
		return provider + `
resource "hrobot_server" "app" {
  product_id = "AX42-1"
` + body + `
}
`
	}
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: config(provider, `location = "FSN1"
  addons = ["primary_ipv4"]
  name = "app"`),
				ConfigStateChecks: []statecheck.StateCheck{
					expectServer("server_number", knownvalue.Int64Exact(1000)),
					expectServer("name", knownvalue.StringExact("app")),
					expectServer("product", knownvalue.StringExact("AX42")),
					expectServer("datacenter", knownvalue.StringExact("FSN1-DC1")),
					expectServer("ipv4_address", knownvalue.NotNull()),
					expectServer("status", knownvalue.StringExact("ready")),
					expectServer("transaction_id", knownvalue.NotNull()),
					expectServer("cancellation_date", knownvalue.StringExact("now")),
				},
			},
			{
				Config: config(provider, `location = "FSN1"
  addons = ["primary_ipv4"]
  name = "db"`),
				ConfigPlanChecks:  expectAction(plancheck.ResourceActionUpdate),
				ConfigStateChecks: []statecheck.StateCheck{expectServer("name", knownvalue.StringExact("db"))},
			},
			{ // addons are order-only
				Config: config(provider, `location = "FSN1"
  name = "db"`),
				PlanOnly: true,
			},
			{
				Config: config(provider, `location = "HEL1"
  name = "db"`),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionDestroyBeforeCreate),
				ConfigStateChecks: []statecheck.StateCheck{
					expectServer("server_number", knownvalue.Int64Exact(1001)),
					expectServer("ipv4_address", knownvalue.Null()),
				},
			},
			{
				Config: config(provider, `location = "HEL1"
  cancellation_date = "2000-01-01"
  reserve_location = true`),
			},
			{
				Config:      provider + noServers,
				ExpectError: regexp.MustCompile(`Cancellation date too early`),
			},
			{
				Config: config(provider, `location = "HEL1"
  reserve_location = true`),
			},
			{
				Config:      provider + noServers,
				ExpectError: regexp.MustCompile(`Location cannot be reserved`),
			},
			{
				Config: config(provider, `location = "HEL1"`),
			},
			{
				Config: provider + noServers,
			},
			{
				Config: provider + noServers,
				ConfigStateChecks: []statecheck.StateCheck{statecheck.ExpectKnownValue("data.hrobot_servers.all",
					tfjsonpath.New("servers"), knownvalue.ListSizeExact(0))},
			},
		}}
	}, ax42Product)
}

// pendingConfig orders a server and stops waiting for it at once.
func pendingConfig(provider, name string) string {
	return provider + `
resource "hrobot_server" "app" {
  product_id = "AX42-1"
  location   = "FSN1"
  ` + name + `

  timeouts {
    create = "1ns"
  }
}
`
}

func TestAccServerPendingOrder(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: pendingConfig(provider, `name = "app"`),
				ConfigStateChecks: []statecheck.StateCheck{
					expectServer("status", knownvalue.StringExact(client.TransactionInProcess)),
					expectServer("server_number", knownvalue.Null()),
					expectServer("name", knownvalue.StringExact("app")),
				},
				ExpectNonEmptyPlan: true, // delivered on the next read with Robot's name
			},
			{
				Config: pendingConfig(provider, `name = "app"`),
				ConfigStateChecks: []statecheck.StateCheck{
					expectServer("server_number", knownvalue.Int64Exact(1000)),
					expectServer("name", knownvalue.StringExact("app")),
					expectServer("status", knownvalue.StringExact("ready")),
				},
			},
		}}
	}, ax42Product, fake.WithDeliveryAfter(1))
}

func TestAccServerPendingOrderIsNotCancelled(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: pendingConfig(provider, ""),
			},
			{ // changes wait for the delivery
				Config:           pendingConfig(provider, `name = "app"`),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
				ConfigStateChecks: []statecheck.StateCheck{
					expectServer("status", knownvalue.StringExact(client.TransactionInProcess)),
					expectServer("name", knownvalue.StringExact("app")),
				},
			},
			{
				Config:      provider + noServers,
				ExpectError: regexp.MustCompile(`Server not delivered yet`),
			},
			{
				Config: provider + forgetServer,
			},
		}}
	}, ax42Product, fake.WithDeliveryAfter(1000))
}

// importConfig imports server number as hrobot_server.app; an empty location is left out.
func importConfig(provider string, number int, productID, location string) string {
	if location != "" {
		location = `location = "` + location + `"`
	}
	return provider + `
import {
  to = hrobot_server.app
  id = "` + strconv.Itoa(number) + `"
}

resource "hrobot_server" "app" {
  product_id = "` + productID + `"
  ` + location + `
}
`
}

var existingServers = fake.WithServers(
	fake.Server{Number: 1, Name: "old", Product: "AX42", DC: "FSN1-DC14", Status: "ready", IPv6Net: "2001:db8:1::"},
	fake.Server{Number: 2, Product: "AX42", DC: "FSN1-DC14", Status: "ready", IPv6Net: "2001:db8:2::", Cancelled: true},
)

func TestAccServerImport(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config:      importConfig(provider, 1, "AX52-1", "FSN1"),
				ExpectError: regexp.MustCompile(`Server 1 is a AX42, not a AX52-1`),
			},
			{
				Config:      importConfig(provider, 1, "AX42-1", "HEL1"),
				ExpectError: regexp.MustCompile(`Server 1 is in FSN1-DC14, not in HEL1`),
			},
			{
				Config:      importConfig(provider, 2, "AX42-1", "FSN1"),
				ExpectError: regexp.MustCompile(`Server 2 is cancelled`),
			},
			{
				Config:           importConfig(provider, 1, "AX42-1", "FSN1"),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate), // records the order attributes
				ConfigStateChecks: []statecheck.StateCheck{
					expectServer("product_id", knownvalue.StringExact("AX42-1")),
					expectServer("name", knownvalue.StringExact("old")),
					expectServer("transaction_id", knownvalue.Null()),
				},
			},
			{ // the location the server is in is no move
				Config:           importConfig(provider, 1, "AX42-1", ""),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
			},
			{
				Config:           importConfig(provider, 1, "AX42-1", "FSN1"),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
			},
			{
				Config:            importConfig(provider, 1, "AX42-1", "HEL1"),
				ConfigPlanChecks:  expectAction(plancheck.ResourceActionDestroyBeforeCreate),
				ConfigStateChecks: []statecheck.StateCheck{expectServer("server_number", knownvalue.Int64Exact(1000))},
			},
		}}
	}, existingServers, ax42Product)
}

func TestAccServerSafetySwitches(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{
			ProtoV6ProviderFactories: testProviders(func(string) string { return "" }),
			Steps: []resource.TestStep{
				{
					Config: provider + `
resource "hrobot_server" "new" {
  product_id = "AX42-1"
  location   = "FSN1"
}
`,
					ExpectError: regexp.MustCompile(envAllowOrder + `=true`),
				},
				{
					Config: importConfig(provider, 1, "AX42-1", "FSN1"),
				},
				{
					Config:      importConfig(provider, 1, "AX42-1", "HEL1"),
					ExpectError: regexp.MustCompile(`(?s)` + envAllowCancel + `=true.*` + envAllowOrder + `=true`),
				},
				{
					Config:      provider + noServers,
					ExpectError: regexp.MustCompile(envAllowCancel + `=true`),
				},
				{
					Config: provider + forgetServer,
				},
			},
		}
	}, ax42Product, existingServers)
}

// robotClient returns a client of the real API behind the validating proxy.
func robotClient(t *testing.T) *client.Client {
	t.Helper()
	cfg, _ := resolveConfig(providerModel{}, os.Getenv) // checked by robotEndpoint
	cfg.Endpoint = startProxy(t, robotEndpoint(t))
	return client.New(cfg)
}

// TestAccServerOrderReads checks the answers the resource relies on against the spec:
// the orders, and the cancellation state of the first server of the account.
func TestAccServerOrderReads(t *testing.T) {
	t.Run("robot", func(t *testing.T) {
		skipUnlessRobot(t, false)
		c := robotClient(t)
		if _, err := c.ServerTransactions(t.Context()); err != nil {
			t.Fatal(err)
		}
		servers, err := c.Servers(t.Context())
		if err != nil || len(servers) == 0 {
			t.Skipf("no server to read the cancellation of (%v)", err)
		}
		if _, err := c.ServerCancellation(t.Context(), servers[0].Number); err != nil {
			t.Fatal(err)
		}
	})
}

// TestAccServerTestOrder sends a test order to the real API, which checks it without placing
// it; the proxy checks the request and the answer against the spec. Terraform cannot run
// it: no server is ever delivered.
func TestAccServerTestOrder(t *testing.T) {
	t.Run("robot", func(t *testing.T) {
		skipUnlessRobot(t, true)
		c := robotClient(t)

		products, err := c.Products(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(products, func(p client.Product) bool { return len(p.Locations) > 0 })
		if i < 0 {
			t.Fatal("no product is offered at any location")
		}
		p := products[i]
		order := client.Order{ProductID: p.ID, Location: p.Locations[0], Addons: []string{"primary_ipv4"}, Test: true}
		tx, err := c.OrderServer(t.Context(), order)
		if err != nil || tx.Product.ID != p.ID {
			t.Fatalf("test order of %s in %s = %+v, %v", p.ID, p.Locations[0], tx, err)
		}
	})
}
