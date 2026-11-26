package client

import (
	"context"
	"slices"
	"sync"
)

// Server is a dedicated server as listed by Robot.
type Server struct {
	Number     int    `json:"server_number"`
	Name       string `json:"server_name"`
	Product    string `json:"product"`
	Datacenter string `json:"dc"`
	// IPv4 is the main IPv4 address, nil for IPv6-only servers.
	IPv4    *string  `json:"server_ip"`
	IPv6Net string   `json:"server_ipv6_net"`
	IPs     []string `json:"ip"`
	Subnets []Subnet `json:"subnet"`
	Status  string   `json:"status"`
	// Cancelled is set once a cancellation is ordered.
	Cancelled bool `json:"cancelled"`
}

// Subnet is a subnet routed to a server.
type Subnet struct {
	IP   string `json:"ip"`
	Mask string `json:"mask"`
}

// serverCache keeps the server list for the life of the client: GET /server allows
// 200 requests per hour, and Terraform reads every server of a configuration.
type serverCache struct {
	mu      sync.Mutex
	servers []Server // nil until loaded
}

// Servers lists all servers. The list is fetched once; concurrent callers wait for it.
// The servers share their slices and pointers with the cache and must not be modified.
func (c *Client) Servers(ctx context.Context) ([]Server, error) {
	c.serverCache.mu.Lock()
	defer c.serverCache.mu.Unlock()
	if c.serverCache.servers == nil {
		servers, err := list[Server](ctx, c, "/server", "server")
		if err != nil {
			return nil, err
		}
		c.serverCache.servers = servers
	}
	return slices.Clone(c.serverCache.servers), nil
}

// Server returns the server with the given number, or nil if there is none.
func (c *Client) Server(ctx context.Context, number int) (*Server, error) {
	servers, err := c.Servers(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(servers, func(s Server) bool { return s.Number == number })
	if i < 0 {
		return nil, nil
	}
	return &servers[i], nil
}
