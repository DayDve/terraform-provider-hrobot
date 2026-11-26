package fake

import (
	"reflect"
	"testing"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

func TestServers(t *testing.T) {
	ip := "192.0.2.1"
	c := client.New(client.Config{Endpoint: Start(t, WithServers(
		Server{Number: 2, Name: "b", IPv4: &ip, IPs: []string{ip}, Subnets: []Subnet{{IP: "2001:db8::", Mask: "64"}}},
		Server{Number: 1, Name: "a"}, // IPv6 only, no IPs or subnets: null in the response
	)), Username: Username, Password: Password})

	got, err := c.Servers(t.Context())
	want := []client.Server{
		{Number: 1, Name: "a"},
		{Number: 2, Name: "b", IPv4: &ip, IPs: []string{ip}, Subnets: []client.Subnet{{IP: "2001:db8::", Mask: "64"}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Servers() = %+v, %v; want %+v", got, err, want)
	}
}

func TestServersEmpty(t *testing.T) {
	c := client.New(client.Config{Endpoint: Start(t), Username: Username, Password: Password})
	if got, err := c.Servers(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("Servers() = %+v, %v; want none", got, err)
	}
}
