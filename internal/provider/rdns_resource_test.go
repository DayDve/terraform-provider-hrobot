package provider

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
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

const (
	rdnsIPv4     = "192.0.2.10"
	rdnsIPv6     = "2001:db8:1::1"
	rdnsHetzner  = "static.10.2.0.192.clients.your-server.de"
	rdnsAddrIPv4 = "hrobot_rdns.v4"
)

func rdnsConfig(provider string, ptrs map[string]string) string {
	config := provider
	for name, ip := range map[string]string{"v4": rdnsIPv4, "v6": rdnsIPv6} {
		if ptr, ok := ptrs[name]; ok {
			config += fmt.Sprintf("\nresource \"hrobot_rdns\" %q {\n  ip  = %q\n  ptr = %q\n}\n", name, ip, ptr)
		}
	}
	return config
}

// rdnsFake starts a fake with a server owning rdnsIPv4 and rdnsIPv6, and returns its
// provider configuration and a client of it.
func rdnsFake(t *testing.T) (string, *client.Client) {
	t.Helper()
	ip := rdnsIPv4
	endpoint := fake.Start(t, fake.WithServers(fake.Server{Number: 1, IPv4: &ip, IPv6Net: "2001:db8:1::"}))
	return fakeProvider(endpoint), client.New(client.Config{Endpoint: endpoint, Username: fake.Username, Password: fake.Password})
}

func TestAccRDNS(t *testing.T) {
	t.Parallel()
	provider, robot := rdnsFake(t)
	both := map[string]string{"v4": "app.example.com", "v6": "app6.example.com"}
	resource.UnitTest(t, withProvider(resource.TestCase{
		Steps: []resource.TestStep{
			{ // replaces what Hetzner set up
				Config: rdnsConfig(provider, both),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(rdnsAddrIPv4, tfjsonpath.New("ptr"), knownvalue.StringExact("app.example.com")),
				},
			},
			{
				Config: rdnsConfig(provider, map[string]string{"v4": "www.example.com", "v6": "app6.example.com"}),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(rdnsAddrIPv4, plancheck.ResourceActionUpdate),
				}},
				Check: func(*terraform.State) error {
					e, err := robot.RDNS(t.Context(), rdnsIPv4)
					if err == nil && e.PTR != "www.example.com" {
						err = fmt.Errorf("PTR in Robot = %s, want www.example.com", e.PTR)
					}
					return err
				},
			},
			{
				Config:          rdnsConfig(provider, map[string]string{"v4": "www.example.com", "v6": "app6.example.com"}),
				ResourceName:    "hrobot_rdns.v6",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportStateId:   "2001:db8:1:0::1", // written otherwise
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if e, err := robot.RDNS(t.Context(), rdnsIPv4); err != nil || e.PTR != rdnsHetzner {
				t.Errorf("IPv4 entry once destroyed = %+v, %v; want the PTR Hetzner sets up", e, err)
			}
			if _, err := robot.RDNS(t.Context(), rdnsIPv6); !client.IsNotFound(err) {
				t.Errorf("IPv6 entry once destroyed: %v, want none", err)
			}
			return nil
		},
	}, allowAll))
}

func TestAccRDNSSetOutside(t *testing.T) {
	t.Parallel()
	provider, robot := rdnsFake(t)
	setOutside := func(ptr string) func() {
		return func() {
			if _, err := robot.SetRDNS(t.Context(), rdnsIPv4, ptr); err != nil {
				t.Fatal(err)
			}
		}
	}
	config := rdnsConfig(provider, map[string]string{"v4": "app.example.com"})
	resource.UnitTest(t, withProvider(resource.TestCase{Steps: []resource.TestStep{
		{
			PreConfig:   setOutside("mail.example.com"),
			Config:      config,
			ExpectError: regexp.MustCompile(`points to mail\.example\.com, not to what Hetzner sets up`),
		},
		{ // the older form Hetzner set up
			PreConfig: setOutside("static.192-0-2-10.clients.your-server.de"),
			Config:    config,
		},
		{ // deleted outside: leaves the state
			PreConfig: func() {
				if err := robot.DeleteRDNS(t.Context(), rdnsIPv4); err != nil {
					t.Fatal(err)
				}
			},
			Config:             config,
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		},
		{ // the address is gone with its server: leaves the state, and destroy succeeds
			PreConfig: func() {
				if err := robot.CancelServer(t.Context(), 1, "now", false); err != nil {
					t.Fatal(err)
				}
			},
			Config:             config,
			PlanOnly:           true,
			ExpectNonEmptyPlan: true,
		},
	}}, allowAll))
}

func TestAccRDNSValues(t *testing.T) {
	testAccFake(t, func(_ *testing.T, provider string) resource.TestCase {
		step := func(ip, ptr, want string) resource.TestStep {
			return resource.TestStep{
				Config:      provider + fmt.Sprintf("resource \"hrobot_rdns\" \"x\" {\n  ip  = %q\n  ptr = %q\n}\n", ip, ptr),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(want),
			}
		}
		return resource.TestCase{Steps: []resource.TestStep{
			step("2001:db8:0::1", "app.example.com", `IP address as Robot writes it`),
			step("2001:DB8::1", "app.example.com", `IP address as Robot writes it`),
			step("app.example.com", "app.example.com", `IP address as Robot writes it`),
			step("::ffff:192.0.2.10", "app.example.com", `IP address as Robot writes it`),
			step("fe80::1%eth0", "app.example.com", `IP address as Robot writes it`),
			step(rdnsIPv4, "App.example.com", `lower-case host name`),
			step(rdnsIPv4, "app.example.com.", `lower-case host name`),
			step(rdnsIPv4, "app", `lower-case host name`),
		}}
	})
}

// TestAccRDNSReads checks the reverse DNS entry of the main address of a server of the
// account against the spec.
func TestAccRDNSReads(t *testing.T) {
	t.Run("robot", func(t *testing.T) {
		skipUnlessRobot(t, false)
		c := robotClient(t)
		servers, err := c.Servers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(servers, func(s client.Server) bool { return s.IPv4 != nil })
		if i < 0 {
			t.Skip("no server with an IPv4 address")
		}
		if _, err := c.RDNS(t.Context(), *servers[i].IPv4); err != nil {
			t.Fatal(err)
		}
	})
}

func TestIsHetznerPTR(t *testing.T) {
	v4, v6 := netip.MustParseAddr(rdnsIPv4), netip.MustParseAddr(rdnsIPv6)
	for _, tt := range []struct {
		addr netip.Addr
		ptr  string
		want bool
	}{
		{v4, rdnsHetzner, true},
		{v4, "static.192-0-2-10.clients.your-server.de", true},
		{v4, "static.10-2-0-192.clients.your-server.de", true},
		{v4, "static.11.2.0.192.clients.your-server.de", false}, // of another address
		{v4, "app.example.com", false},
		{v6, rdnsHetzner, false},
	} {
		if got := isHetznerPTR(tt.addr, tt.ptr); got != tt.want {
			t.Errorf("isHetznerPTR(%s, %s) = %v, want %v", tt.addr, tt.ptr, got, tt.want)
		}
	}
}
