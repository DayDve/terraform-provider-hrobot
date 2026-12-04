package provider

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
	"github.com/DayDve/terraform-provider-hrobot/internal/fake"
)

const vswitchAddr = "hrobot_vswitch.lan"

// vswitchConfig configures hrobot_vswitch.lan with the given lines.
func vswitchConfig(provider, name string, vlan int, lines ...string) string {
	return provider + fmt.Sprintf(`
resource "hrobot_vswitch" "lan" {
  name = %q
  vlan = %d
  %s
}
`, name, vlan, strings.Join(lines, "\n  "))
}

func expectVSwitch(attr string, value knownvalue.Check) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(vswitchAddr, tfjsonpath.New(attr), value)
}

func expectMembers(numbers ...int64) statecheck.StateCheck {
	members := make([]knownvalue.Check, len(numbers))
	for i, n := range numbers {
		members[i] = knownvalue.Int64Exact(n)
	}
	return expectVSwitch("servers", knownvalue.SetExact(members))
}

func vswitchID(s *terraform.State) (string, error) {
	return s.RootModule().Resources[vswitchAddr].Primary.Attributes["id"], nil
}

func TestAccVSwitch(t *testing.T) {
	testAcc(t, func(_ *testing.T, provider string) resource.TestCase {
		name, vlan := testName(), acctest.RandIntRange(4000, 4091)
		renamed := vswitchConfig(provider, name+"-renamed", vlan+1)
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: vswitchConfig(provider, name, vlan),
				ConfigStateChecks: []statecheck.StateCheck{
					expectVSwitch("id", knownvalue.NotNull()),
					expectVSwitch("vlan", knownvalue.Int64Exact(int64(vlan))),
					expectMembers(),
					expectVSwitch("cancelled", knownvalue.Bool(false)),
					expectVSwitch("subnets", knownvalue.ListSizeExact(0)),
					expectVSwitch("cloud_networks", knownvalue.ListSizeExact(0)),
				},
			},
			{
				Config: renamed,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(vswitchAddr, plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{expectVSwitch("name", knownvalue.StringExact(name+"-renamed"))},
			},
			{
				Config:            renamed,
				ResourceName:      vswitchAddr,
				ImportState:       true,
				ImportStateKind:   resource.ImportBlockWithID,
				ImportStateIdFunc: vswitchID,
			},
			{
				Config: renamed + `
data "hrobot_vswitch" "by_name" {
  name = hrobot_vswitch.lan.name
}

data "hrobot_vswitch" "by_id" {
  id = hrobot_vswitch.lan.id
}
`,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.hrobot_vswitch.by_name", tfjsonpath.New("vlan"), knownvalue.Int64Exact(int64(vlan+1))),
					statecheck.ExpectKnownValue("data.hrobot_vswitch.by_id", tfjsonpath.New("name"), knownvalue.StringExact(name+"-renamed")),
				},
			},
		}}
	})
}

func TestAccVSwitchServers(t *testing.T) {
	t.Parallel()
	endpoint := fake.Start(t, fake.WithServers(fake.Server{Number: 1}, fake.Server{Number: 2}, fake.Server{Number: 3, VSwitchFails: true}))
	config := func(lines ...string) string { return vswitchConfig(fakeProvider(endpoint), "lan", 4000, lines...) }
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{
			Config:            config(`servers = [1]`),
			ConfigStateChecks: []statecheck.StateCheck{expectMembers(1)},
		},
		{
			Config:            config(`servers = [2]`),
			ConfigStateChecks: []statecheck.StateCheck{expectMembers(2)},
		},
		{ // a member cancelled outside Terraform is no member
			PreConfig: func() {
				robot := client.New(client.Config{Endpoint: endpoint, Username: fake.Username, Password: fake.Password})
				if err := robot.CancelServer(t.Context(), 2, "now", false); err != nil {
					t.Fatal(err)
				}
			},
			Config:             config(`servers = [2]`),
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		},
		{
			Config:      config(`servers = [1, 3]`),
			ExpectError: regexp.MustCompile(`Robot did not connect server 3 to vSwitch 1`),
		},
		{ // the failed server is no member: the next plan connects it again
			Config:           config(`servers = [1, 3]`),
			ConfigPlanChecks: expectVSwitchAction(plancheck.ResourceActionUpdate),
			ExpectError:      regexp.MustCompile(`Robot did not connect server 3`),
		},
		{
			Config:      config(`servers = [null]`),
			ExpectError: regexp.MustCompile(`Server not delivered`),
		},
		{
			Config:            config(),
			ConfigStateChecks: []statecheck.StateCheck{expectMembers()},
		},
	}}, allowAll))
}

// TestAccVSwitchOrderedServer connects a server ordered by the same apply, whose number is
// unknown at plan time.
func TestAccVSwitchOrderedServer(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: vswitchConfig(serverConfig(provider, `product_id = "AX42-1"
  location = "FSN1"`), "lan", 4000, `servers = [hrobot_server.app.server_number]`),
				ConfigStateChecks: []statecheck.StateCheck{expectMembers(1000)},
			},
			{Config: provider + noServers},
		}}
	}, ax42Product)
}

func expectVSwitchAction(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(vswitchAddr, action)}}
}

// TestAccVSwitchCancelledOutside checks that a vSwitch cancelled at a later date in Robot
// stays in state and leaves it on destroy without a request: Robot refuses a second
// cancellation.
func TestAccVSwitchCancelledOutside(t *testing.T) {
	endpoint := fake.Start(t)
	provider := fakeProvider(endpoint)
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{Config: vswitchConfig(provider, "lan", 4000)},
		{
			PreConfig:         func() { cancelLater(t, endpoint, 1) },
			Config:            vswitchConfig(provider, "lan", 4000),
			ConfigStateChecks: []statecheck.StateCheck{expectVSwitch("cancelled", knownvalue.Bool(true))},
		},
	}}, allowAll))
}

// cancelLater cancels a vSwitch of the fake at endpoint at a later date, as the web
// interface may.
func cancelLater(t *testing.T, endpoint string, id int) {
	form := url.Values{"cancellation_date": {"2099-12-31"}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, fmt.Sprintf("%s/vswitch/%d", endpoint, id),
		strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth(fake.Username, fake.Password)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancelling vSwitch %d: %s", id, resp.Status)
	}
}

func TestAccVSwitchDataSourceNetworks(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		network := func(attr string, i int, field string) tfjsonpath.Path {
			return tfjsonpath.New(attr).AtSliceIndex(i).AtMapKey(field)
		}
		expect := func(path tfjsonpath.Path, value knownvalue.Check) statecheck.StateCheck {
			return statecheck.ExpectKnownValue("data.hrobot_vswitch.lan", path, value)
		}
		return resource.TestCase{Steps: []resource.TestStep{{
			Config: provider + `
data "hrobot_vswitch" "lan" {
  id = 7
}
`,
			ConfigStateChecks: []statecheck.StateCheck{
				expect(network("subnets", 0, "mask"), knownvalue.Int64Exact(29)),
				expect(network("subnets", 0, "gateway"), knownvalue.StringExact("192.0.2.1")),
				expect(network("cloud_networks", 0, "id"), knownvalue.Int64Exact(3)),
				expect(network("cloud_networks", 0, "ip"), knownvalue.StringExact("10.0.2.0")),
			},
		}}}
	}, fake.WithVSwitches(fake.VSwitch{
		ID: 7, Name: "lan", VLAN: 4000,
		Subnets:       []fake.VSwitchNetwork{{IP: "192.0.2.0", Mask: 29, Gateway: "192.0.2.1"}},
		CloudNetworks: []fake.VSwitchNetwork{{ID: 3, IP: "10.0.2.0", Mask: 24, Gateway: "10.0.2.1"}},
	}))
}

func TestAccVSwitchDataSourceAmbiguousName(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		two := provider + `
resource "hrobot_vswitch" "a" {
  name = "lan"
  vlan = 4000
}

resource "hrobot_vswitch" "b" {
  name = "lan"
  vlan = 4001
}
`
		return resource.TestCase{Steps: []resource.TestStep{
			{Config: two},
			{
				Config: two + `
data "hrobot_vswitch" "lan" {
  name = "lan"
}
`,
				ExpectError: regexp.MustCompile(`2 vSwitches are named "lan" \(1, 2\): look the vSwitch up by its ID`),
			},
		}}
	})
}

// TestAccVSwitchReads checks the vSwitches of the account against the spec.
func TestAccVSwitchReads(t *testing.T) {
	t.Run("robot", func(t *testing.T) {
		skipUnlessRobot(t, false)
		c := robotClient(t)
		all, err := c.VSwitches(t.Context())
		if err == nil && len(all) > 0 {
			_, err = c.VSwitch(t.Context(), all[0].ID)
		}
		if err != nil {
			t.Fatal(err)
		}
	})
}
