package client

import "context"

// Product is a standard server product that can be ordered.
type Product struct {
	// ID is the product variant to order, e.g. AX42-1.
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description []string `json:"description"`
	Traffic     string   `json:"traffic"`
	// Dists are the images Hetzner can install, e.g. "Debian 13 base".
	Dists     []string `json:"dist"`
	Locations []string `json:"location"`
	Addons    []Addon  `json:"orderable_addons"`
}

// Addon is something that can be ordered with a product, e.g. primary_ipv4.
type Addon struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Min  int    `json:"min"`
	Max  int    `json:"max"`
}

// Products lists the standard products for ordering.
func (c *Client) Products(ctx context.Context) ([]Product, error) {
	return list[Product](ctx, c, "/order/server/product", "product")
}
