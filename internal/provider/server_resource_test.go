// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/compare"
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
	Dists:  []string{"Rescue system", "Debian 13 base", "Ubuntu 24.04 LTS base"},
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

// serverConfig configures hrobot_server.app with body, ordered with a key of the account.
func serverConfig(provider, body string) string {
	return orderConfig(provider, "hrobot_server", body)
}

// orderConfig configures a server resource "app" of a type with body, ordered with a key of
// the account.
func orderConfig(provider, typ, body string) string {
	return provider + `
resource "hrobot_ssh_key" "order" {
  name       = "order"
  public_key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPD5TU1/lU9VE9aVGCmOOq2RMgODm/djEg5upjZ6nTL9"
}

resource "` + typ + `" "app" {
  authorized_keys = [hrobot_ssh_key.order.fingerprint]
  ` + body + `
}
`
}

func expectServer(attr string, value knownvalue.Check) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New(attr), value)
}

func expectAction(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(serverAddr, action)}}
}

func TestAccServerResource(t *testing.T) {
	config := func(provider, body string) string {
		return serverConfig(provider, `product_id = "AX42-1"
  `+body)
	}
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: config(provider, `location = "FSN1"
  addons = ["primary_ipv4"]
  name = "app"
  dist = "Debian 13 base"`),
				ConfigStateChecks: []statecheck.StateCheck{
					expectServer("dist", knownvalue.StringExact("Debian 13 base")),
					expectServer("boot", knownvalue.StringExact("normal")),
					expectServer("server_number", knownvalue.Int64Exact(1000)),
					expectServer("name", knownvalue.StringExact("app")),
					expectServer("product", knownvalue.StringExact("AX42")),
					expectServer("datacenter", knownvalue.StringExact("FSN1-DC1")),
					expectServer("ipv4_address", knownvalue.NotNull()),
					expectServer("status", knownvalue.StringExact("ready")),
					expectServer("transaction_id", knownvalue.NotNull()),
					expectServer("cancellation_date", knownvalue.StringExact("now")),
					expectServer("host_key_fingerprints", knownvalue.MapSizeExact(3)),
				},
			},
			{
				Config: config(provider, `location = "FSN1"
  addons = ["primary_ipv4"]
  name = "db"`),
				ConfigPlanChecks:  expectAction(plancheck.ResourceActionUpdate),
				ConfigStateChecks: []statecheck.StateCheck{expectServer("name", knownvalue.StringExact("db"))},
			},
			{ // keys are used by the order only
				Config: strings.Replace(config(provider, `location = "FSN1"
  addons = ["primary_ipv4"]
  name = "db"`), "[hrobot_ssh_key.order.fingerprint]", `["00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"]`, 1),
				PlanOnly: true,
			},
			{
				Config: config(provider, `location = "FSN1"
  name = "db"`),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
				ConfigStateChecks: []statecheck.StateCheck{
					expectServer("ipv4_address", knownvalue.Null()),
					expectServer("ips", knownvalue.ListSizeExact(0)),
					expectServer("addons", knownvalue.ListSizeExact(0)),
				},
			},
			{
				Config: config(provider, `location = "FSN1"
  addons = ["primary_ipv4"]
  name = "db"`),
				ExpectError: regexp.MustCompile(`Addons cannot be changed`),
			},
			{ // a replacement is planned again as an order
				Config: config(provider, `location = "HEL1"
  dist = "Windows"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Image not offered`),
			},
			{
				Config: config(provider, `location = "HEL1"
  boot = "normal"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Boot differs from the order`),
			},
			{
				Config: config(provider, `location = "HEL1"
  name = "db"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{ // planned as a new order
					plancheck.ExpectResourceAction(serverAddr, plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectUnknownValue(serverAddr, tfjsonpath.New("server_number")),
					plancheck.ExpectUnknownValue(serverAddr, tfjsonpath.New("ipv4_address")),
				}},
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

// TestAccServerIPv4CancelledOutside checks that state follows an IPv4 address cancelled in
// the web interface, and that the configuration has to follow too.
func TestAccServerIPv4CancelledOutside(t *testing.T) {
	t.Parallel()
	provider, robot := fakeAccount(t, ax42Product)
	config := func(addons string) string {
		return serverConfig(provider, `product_id = "AX42-1"
  location = "FSN1"
  `+addons)
	}
	cancelOutside := func() {
		srv, err := robot.Server(t.Context(), 1000)
		if err == nil && srv != nil && srv.IPv4 != nil {
			err = robot.CancelIP(t.Context(), *srv.IPv4)
		}
		if err != nil || srv == nil {
			t.Fatalf("cancelling the IPv4 address of %+v: %v", srv, err)
		}
	}
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{Config: config(`addons = ["primary_ipv4"]`)},
		{
			PreConfig:   cancelOutside,
			Config:      config(`addons = ["primary_ipv4"]`),
			ExpectError: regexp.MustCompile(`Addons cannot be changed`),
		},
		{ // nothing to do once the configuration follows
			Config:           config(""),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			ConfigStateChecks: []statecheck.StateCheck{
				expectServer("addons", knownvalue.ListSizeExact(0)),
				expectServer("ipv4_address", knownvalue.Null()),
			},
		},
		{Config: provider + noServers},
	}}, allowAll))
}

// expectServerAction expects an update that installs or resets the server, whose status is
// unknown until then.
var expectServerAction = resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
	plancheck.ExpectResourceAction(serverAddr, plancheck.ResourceActionUpdate),
	plancheck.ExpectUnknownValue(serverAddr, tfjsonpath.New("status")),
}}

func TestAccServerBoot(t *testing.T) {
	t.Parallel()
	provider := fakeProvider(fake.Start(t, ax42Product))
	config := func(body string) string {
		return serverConfig(provider, `product_id = "AX42-1"
  location = "FSN1"
  `+body)
	}
	var switchesOff atomic.Bool
	getenv := func(key string) string {
		if switchesOff.Load() {
			return ""
		}
		return allowAll(key)
	}
	turnSwitches := func(off bool) func() { return func() { switchesOff.Store(off) } }
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{
			Config:      config(`boot = "normal"`),
			ExpectError: regexp.MustCompile(`Boot differs from the order`),
		},
		{
			Config:      config(`dist = "Rescue system"`),
			ExpectError: regexp.MustCompile(`dist`),
		},
		{
			Config:      config(`dist = "Windows"`),
			ExpectError: regexp.MustCompile(`(?s)Image not offered.*AX42-1 offers: Debian 13 base, Ubuntu 24.04 LTS base`),
		},
		{
			Config: config(""),
			ConfigStateChecks: []statecheck.StateCheck{
				expectServer("dist", knownvalue.Null()),
				expectServer("boot", knownvalue.StringExact("rescue")),
				expectServer("install_count", knownvalue.Int64Exact(0)),
			},
		},
		{ // there is no dist in state to keep instead
			PreConfig:   turnSwitches(true),
			Config:      config(`dist = "Debian 13 base"`),
			ExpectError: regexp.MustCompile(`Server action not allowed`),
		},
		{
			PreConfig:   turnSwitches(false),
			Config:      config(`install_count = 1`),
			ExpectError: regexp.MustCompile(`Nothing to install`),
		},
		{
			Config:           config(`dist = "Debian 13 base"`),
			ConfigPlanChecks: expectServerAction,
			ConfigStateChecks: []statecheck.StateCheck{
				expectServer("dist", knownvalue.StringExact("Debian 13 base")),
				expectServer("boot", knownvalue.StringExact("normal")),
			},
		},
		{
			Config: config(`dist = "Ubuntu 24.04 LTS base"
  timeouts {
    update = "1ns"
  }`),
			ExpectError: regexp.MustCompile(`did not boot the linux job`),
		},
		{ // the failed installation is repeated
			Config:            config(`dist = "Ubuntu 24.04 LTS base"`),
			ConfigPlanChecks:  expectServerAction,
			ConfigStateChecks: []statecheck.StateCheck{expectServer("dist", knownvalue.StringExact("Ubuntu 24.04 LTS base"))},
		},
		{
			Config:            config(`install_count = 1`),
			ConfigPlanChecks:  expectServerAction,
			ConfigStateChecks: []statecheck.StateCheck{expectServer("install_count", knownvalue.Int64Exact(1))},
		},
		{
			Config:      config(`install_count = 0`),
			ExpectError: regexp.MustCompile(`install_count lowered`),
		},
		{
			Config: config(`dist = "Debian 13 base"
  boot = "rescue"`),
			ExpectError: regexp.MustCompile(`Installation into the rescue system`),
		},
		{
			Config:            config(`boot = "rescue"`),
			ConfigPlanChecks:  expectServerAction,
			ConfigStateChecks: []statecheck.StateCheck{expectServer("boot", knownvalue.StringExact("rescue"))},
		},
		{
			Config:            config(`boot = "normal"`),
			ConfigPlanChecks:  expectServerAction,
			ConfigStateChecks: []statecheck.StateCheck{expectServer("boot", knownvalue.StringExact("normal"))},
		},
		{ // removed from the configuration, the values stay
			Config:   config(""),
			PlanOnly: true,
		},
		{ // ignored without the switches, with a warning
			PreConfig: turnSwitches(true),
			Config:    config(`dist = "Debian 13 base"`),
			PlanOnly:  true,
		},
		{
			Config:   config(`boot = "rescue"`),
			PlanOnly: true,
		},
		{
			PreConfig: turnSwitches(false),
			Config:    provider + forgetServer,
		},
	}}, getenv))
}

// pendingConfig orders a server and stops waiting for it at once.
func pendingConfig(provider, name string) string {
	return serverConfig(provider, `product_id = "AX42-1"
  location   = "FSN1"
  `+name+`

  timeouts {
    create = "1ns"
  }`)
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
			{ // installations and resets wait for the delivery
				Config:   pendingConfig(provider, `boot = "normal"`),
				PlanOnly: true,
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

// orderOnly is the environment that allows ordering and cancelling servers only.
func orderOnly(key string) string {
	if key == envAllowOrder || key == envAllowCancel {
		return "true"
	}
	return ""
}

// TestAccServerOutstandingInstallation checks that an image the order could not install
// is installed by the next apply, without the reinstall switch.
func TestAccServerOutstandingInstallation(t *testing.T) {
	t.Parallel()
	provider := fakeProvider(fake.Start(t, ax42Product, fake.WithDeliveryAfter(1)))
	config := pendingConfig(provider, `dist = "Debian 13 base"`)
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{
			Config: config,
			ConfigStateChecks: []statecheck.StateCheck{
				expectServer("server_number", knownvalue.Null()),
				expectServer("dist", knownvalue.StringExact("Debian 13 base")),
				expectServer("host_key_fingerprints", knownvalue.Null()),
			},
			ExpectNonEmptyPlan: true, // delivered on the next read, then installed
		},
		{ // a failed installation stays outstanding
			Config: serverConfig(provider, `product_id = "AX42-1"
  location = "FSN1"
  dist = "Debian 13 base"
  timeouts {
    create = "1ns"
    update = "1ns"
  }`),
			ExpectError: regexp.MustCompile(`did not boot the linux job`),
		},
		{
			Config:           config,
			ConfigPlanChecks: expectServerAction,
			ConfigStateChecks: []statecheck.StateCheck{
				expectServer("server_number", knownvalue.Int64Exact(1000)),
				expectServer("boot", knownvalue.StringExact("normal")),
				expectServer("host_key_fingerprints", knownvalue.MapSizeExact(3)),
			},
		},
		{Config: provider + noServers},
	}}, orderOnly))
}

// TestAccServerOutstandingInstallationDoneOutside checks that an outstanding installation
// done by Robot outside Terraform completes the order.
func TestAccServerOutstandingInstallationDoneOutside(t *testing.T) {
	t.Parallel()
	provider, robot := fakeAccount(t, ax42Product, fake.WithDeliveryAfter(1))
	config := pendingConfig(provider, `dist = "Debian 13 base"`)
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{
			Config:             config,
			ExpectNonEmptyPlan: true,
		},
		{
			PreConfig:        func() { installOutside(t, robot, "Debian 13 base") },
			Config:           config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			ConfigStateChecks: []statecheck.StateCheck{
				expectServer("boot", knownvalue.StringExact("normal")),
				expectServer("host_key_fingerprints", knownvalue.MapSizeExact(3)),
			},
		},
		{Config: provider + noServers},
	}}, orderOnly))
}

// installOutside installs an image on server 1000 of a fake, as the web interface does,
// with the first key of the account.
func installOutside(t *testing.T, robot *client.Client, dist string) {
	ctx := t.Context()
	keys, err := robot.SSHKeys(ctx)
	if err == nil {
		err = robot.ArmLinux(ctx, 1000, dist, []string{keys[0].Fingerprint})
	}
	if err == nil {
		err = robot.Reset(ctx, 1000, client.ResetHardware)
	}
	if err == nil {
		err = robot.WaitBootTaken(ctx, 1000, client.BootLinux)
	}
	if err != nil {
		t.Fatalf("installing outside Terraform: %v", err)
	}
}

// TestAccServerOutstandingInstallationDropped checks that removing dist while its
// installation is outstanding records the rescue system the server was delivered in.
func TestAccServerOutstandingInstallationDropped(t *testing.T) {
	t.Parallel()
	provider := fakeProvider(fake.Start(t, ax42Product, fake.WithDeliveryAfter(1)))
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{
			Config:             pendingConfig(provider, `dist = "Debian 13 base"`),
			ExpectNonEmptyPlan: true,
		},
		{
			Config:           pendingConfig(provider, ""),
			ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
			ConfigStateChecks: []statecheck.StateCheck{
				expectServer("dist", knownvalue.Null()),
				expectServer("boot", knownvalue.StringExact("rescue")),
			},
		},
		{ // installing it now is a reinstallation
			Config:      pendingConfig(provider, `dist = "Debian 13 base"`),
			ExpectError: regexp.MustCompile(`Server action not allowed`),
		},
		{Config: provider + noServers},
	}}, orderOnly))
}

// TestAccServerInstalledOutside checks that an installation by Robot outside Terraform
// comes into state with its new host keys.
func TestAccServerInstalledOutside(t *testing.T) {
	t.Parallel()
	provider, robot := fakeAccount(t, ax42Product)
	config := func(dist string) string {
		return serverConfig(provider, `product_id = "AX42-1"
  location = "FSN1"
  dist = "`+dist+`"`)
	}
	newKeys := statecheck.CompareValue(compare.ValuesDiffer())
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{
			Config:            config("Debian 13 base"),
			ConfigStateChecks: []statecheck.StateCheck{newKeys.AddStateValue(serverAddr, tfjsonpath.New("host_key_fingerprints"))},
		},
		{ // the configuration follows: nothing to do
			PreConfig:        func() { installOutside(t, robot, "Ubuntu 24.04 LTS base") },
			Config:           config("Ubuntu 24.04 LTS base"),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			ConfigStateChecks: []statecheck.StateCheck{
				expectServer("dist", knownvalue.StringExact("Ubuntu 24.04 LTS base")),
				newKeys.AddStateValue(serverAddr, tfjsonpath.New("host_key_fingerprints")),
			},
		},
		{Config: provider + noServers},
	}}, allowAll))
}

// importConfig imports server number as hrobot_server.app of AX42-1 with body.
func importConfig(provider string, number int, body string) string {
	return serverConfig(provider, `product_id = "AX42-1"
  `+body) + `
import {
  to = hrobot_server.app
  id = "` + strconv.Itoa(number) + `"
}
`
}

var existingServers = fake.WithServers(
	fake.Server{Number: 1, Name: "old", Product: "AX42", DC: "FSN1-DC14", Status: "ready", IPv6Net: "2001:db8:1::"},
	fake.Server{Number: 2, Product: "AX42", DC: "FSN1-DC14", Status: "ready", IPv6Net: "2001:db8:2::", Cancelled: true},
	fake.Server{Number: 3, Product: "AX42", DC: "FSN1-DC14", Status: "ready", IPv6Net: "2001:db8:3::",
		IPv4: new("192.0.2.3"), IPs: []string{"192.0.2.3"}},
	fake.Server{Number: 4, Product: "AX42", DC: "FSN1-DC14", Status: "ready", IPv6Net: "2001:db8:4::", ResetTypes: []string{"man"}},
)

func TestAccServerImport(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: serverConfig(provider, `product_id = "AX52-1"`) + `
import {
  to = hrobot_server.app
  id = "1"
}
`,
				ExpectError: regexp.MustCompile(`Server 1 is a AX42, not a AX52-1`),
			},
			{
				Config:      importConfig(provider, 1, `location = "HEL1"`),
				ExpectError: regexp.MustCompile(`Server 1 is in FSN1-DC14, not in HEL1`),
			},
			{
				Config:      importConfig(provider, 1, `addons = ["primary_ipv4"]`),
				ExpectError: regexp.MustCompile(`Server 1 has an IPv4 address: false`),
			},
			{
				Config:      importConfig(provider, 3, ""),
				ExpectError: regexp.MustCompile(`Server 3 has an IPv4 address: true`),
			},
			{
				Config:      importConfig(provider, 2, `location = "FSN1"`),
				ExpectError: regexp.MustCompile(`Server 2 is cancelled`),
			},
			{
				Config:      importConfig(provider, 4, `boot = "rescue"`),
				ExpectError: regexp.MustCompile(`Server 4 offers no hardware reset, only: man`),
			},
			{
				Config:           importConfig(provider, 1, `location = "FSN1"`),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate), // records the order attributes
				ConfigStateChecks: []statecheck.StateCheck{
					expectServer("product_id", knownvalue.StringExact("AX42-1")),
					expectServer("name", knownvalue.StringExact("old")),
					expectServer("transaction_id", knownvalue.Null()),
				},
			},
			{ // the location the server is in is no move
				Config:           importConfig(provider, 1, ""),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
			},
			{
				Config:           importConfig(provider, 1, `location = "FSN1"`),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
			},
			{
				Config:            importConfig(provider, 1, `location = "HEL1"`),
				ConfigPlanChecks:  expectAction(plancheck.ResourceActionDestroyBeforeCreate),
				ConfigStateChecks: []statecheck.StateCheck{expectServer("server_number", knownvalue.Int64Exact(1000))},
			},
		}}
	}, existingServers, ax42Product)
}

func TestAccServerSafetySwitches(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{
			ProtoV6ProviderFactories: testProviders(func(string) string { return "" }, time.Millisecond),
			Steps: []resource.TestStep{
				{
					Config:      serverConfig(provider, `product_id = "AX42-1"`),
					ExpectError: regexp.MustCompile(envAllowOrder + `=true`),
				},
				{
					Config: importConfig(provider, 3, `addons = ["primary_ipv4"]`),
				},
				{
					Config:      importConfig(provider, 3, ""),
					ExpectError: regexp.MustCompile(envAllowIPCancel + `=true`),
				},
				{ // after import there is nothing to keep instead
					Config: importConfig(provider, 3, `addons = ["primary_ipv4"]
  boot = "rescue"`),
					ExpectError: regexp.MustCompile(`(?s)Server action not allowed.*` + envAllowReset + `=true`),
				},
				{
					Config: importConfig(provider, 3, `location = "HEL1"
  addons = ["primary_ipv4"]`),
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

// TestAccServerOrderReads checks the orders of the account against the spec.
func TestAccServerOrderReads(t *testing.T) {
	testRobot(t, false, func(t *testing.T, c *client.Client) {
		orderableProducts(t, c)
		if _, err := c.ServerTransactions(t.Context(), client.StandardOrder); err != nil {
			t.Fatal(err)
		}
	})
}

// TestAccServerReads checks the answers the resource relies on against the spec: the
// cancellation state, reset types, boot jobs, last installation and firewall of the first
// server of the account.
func TestAccServerReads(t *testing.T) {
	testRobot(t, false, func(t *testing.T, c *client.Client) {
		servers, err := c.Servers(t.Context())
		if err != nil || len(servers) == 0 {
			t.Skipf("no server to read (%v)", err)
		}
		ctx, n := t.Context(), servers[0].Number
		ignore := func(_ any, err error) error { return err }
		for _, read := range []func() error{
			func() error { return ignore(c.ServerCancellation(ctx, n)) },
			func() error { return ignore(c.ResetTypes(ctx, n)) },
			func() error { return ignore(c.BootArmed(ctx, n, client.BootLinux)) },
			func() error { return ignore(c.BootArmed(ctx, n, client.BootRescue)) },
			func() error { return ignore(c.LastInstallation(ctx, n)) },
			func() error { return ignore(c.Firewall(ctx, n)) },
		} {
			if err := read(); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// TestAccServerTestOrder sends a test order of every addon to the real API, which checks it
// without placing it and answers it as cancelled; the proxy checks the request and the answer against the spec.
// Terraform cannot run it: no server is ever delivered.
func TestAccServerTestOrder(t *testing.T) {
	testRobot(t, true, func(t *testing.T, c *client.Client) {
		products := orderableProducts(t, c)
		i := slices.IndexFunc(products, func(p client.Product) bool { return len(p.Locations) > 0 })
		if i < 0 {
			t.Fatal("no product is offered at any location")
		}
		p := products[i]
		sendTestOrder(t, c, client.Order{ProductID: p.ID, Location: p.Locations[0]}, p.Addons)
	})
}

// sendTestOrder sends a test order with every addon offered and a throwaway key.
func sendTestOrder(t *testing.T, c *client.Client, order client.Order, addons []client.Addon) {
	t.Helper()
	key, _ := testPublicKey(t, "")
	k, err := c.CreateSSHKey(t.Context(), testName(), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.DeleteSSHKey(context.WithoutCancel(t.Context()), k.Fingerprint); err != nil {
			t.Error(err)
		}
	})
	order.AuthorizedKeys, order.Test = []string{k.Fingerprint}, true
	for _, a := range addons {
		order.Addons = append(order.Addons, slices.Repeat([]string{a.ID}, min(max(a.Min, 1), a.Max))...)
	}
	tx, err := c.OrderServer(t.Context(), &order)
	if err != nil || string(tx.Product.ID) != order.ProductID || tx.Status != client.TransactionCancelled {
		t.Fatalf("test order %+v = %+v, %v", order, tx, err)
	}
}
