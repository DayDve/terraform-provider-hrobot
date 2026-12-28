// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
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

// drop makes the next read list the servers again, after a change to them.
func (sc *serverCache) drop() {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.servers = nil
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

// RenameServer changes the name of a server.
func (c *Client) RenameServer(ctx context.Context, number int, name string) (Server, error) {
	defer c.serverCache.drop()
	return call[Server](ctx, c, http.MethodPost, serverPath(number), url.Values{"server_name": {name}}, "server")
}

// Cancellation is the cancellation state of a server.
type Cancellation struct {
	// EarliestDate is the earliest possible cancellation date, e.g. 2014-04-15.
	EarliestDate        string `json:"earliest_cancellation_date"`
	Cancelled           bool   `json:"cancelled"`
	ReservationPossible bool   `json:"reservation_possible"`
}

// ServerCancellation returns the cancellation state of a server.
func (c *Client) ServerCancellation(ctx context.Context, number int) (Cancellation, error) {
	return get[Cancellation](ctx, c, serverPath(number)+"/cancellation", "cancellation")
}

// CancelServer cancels a server on the given date, "now" or e.g. 2014-04-15. Robot requires
// reserveLocation whenever a reservation is possible and accepts only false otherwise.
func (c *Client) CancelServer(ctx context.Context, number int, date string, reserveLocation bool) error {
	defer c.serverCache.drop()
	form := url.Values{
		formCancellationDate: {date},
		"reserve_location":   {strconv.FormatBool(reserveLocation)},
	}
	return exec(ctx, c, http.MethodPost, serverPath(number)+"/cancellation", form)
}

// CancelIP cancels an IP address of a server at once, e.g. its main IPv4 address.
func (c *Client) CancelIP(ctx context.Context, ip string) error {
	defer c.serverCache.drop()
	form := url.Values{formCancellationDate: {cancelNow}}
	return exec(ctx, c, http.MethodPost, "/ip/"+url.PathEscape(ip)+"/cancellation", form)
}

func serverPath(number int) string {
	return "/server/" + strconv.Itoa(number)
}
