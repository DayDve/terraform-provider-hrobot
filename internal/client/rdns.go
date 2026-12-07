package client

import (
	"context"
	"net/http"
	"net/url"
)

// RDNS is the reverse DNS entry of an IP address.
type RDNS struct {
	IP  string `json:"ip"`
	PTR string `json:"ptr"` // Robot was seen sending it empty
}

// RDNSEntries returns the reverse DNS entries of the account.
func (c *Client) RDNSEntries(ctx context.Context) ([]RDNS, error) {
	return list[RDNS](ctx, c, "/rdns", "rdns")
}

// RDNS returns the reverse DNS entry of an IP address: 404 if it has none.
func (c *Client) RDNS(ctx context.Context, ip string) (RDNS, error) {
	return get[RDNS](ctx, c, rdnsPath(ip), "rdns")
}

// SetRDNS creates or updates the reverse DNS entry of an IP address.
func (c *Client) SetRDNS(ctx context.Context, ip, ptr string) (RDNS, error) {
	return call[RDNS](ctx, c, http.MethodPost, rdnsPath(ip), url.Values{"ptr": {ptr}}, "rdns")
}

// DeleteRDNS deletes the reverse DNS entry of an IP address.
func (c *Client) DeleteRDNS(ctx context.Context, ip string) error {
	return exec(ctx, c, http.MethodDelete, rdnsPath(ip), nil)
}

func rdnsPath(ip string) string {
	return "/rdns/" + url.PathEscape(ip)
}
