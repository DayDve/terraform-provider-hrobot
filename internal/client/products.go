// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"net/url"
)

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

// AuctionLot is a server offered in the server auction.
type AuctionLot struct {
	ID     ProductID `json:"id"`
	Addons []Addon   `json:"orderable_addons"`
}

// AuctionLots lists the servers of the server auction.
func (c *Client) AuctionLots(ctx context.Context) ([]AuctionLot, error) {
	return list[AuctionLot](ctx, c, "/order/server_market/product", "product")
}

// AuctionLot returns a lot of the server auction, nil once it is sold.
func (c *Client) AuctionLot(ctx context.Context, id string) (*AuctionLot, error) {
	lot, err := get[AuctionLot](ctx, c, "/order/server_market/product/"+url.PathEscape(id), "product")
	if IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &lot, nil
}
