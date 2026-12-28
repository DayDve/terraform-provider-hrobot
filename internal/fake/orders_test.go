// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"testing"
	"time"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

var ax42 = WithProducts(Product{
	ID: "AX42-1", Name: "Dedicated Server AX42-1", Locations: []string{"FSN1", "HEL1"},
	Addons: []Addon{{ID: "primary_ipv4", Name: "Primary IPv4", Max: 1}}, Dists: []string{"Rescue system", "Debian 13 base"},
}, Product{
	ID: "Dell PowerEdge R470 DX154-1", Name: "Dell PowerEdge R470 DX154-1", Locations: []string{"NBG1"},
	Addons: []Addon{{ID: "primary_ipv4", Name: "Primary IPv4", Min: 2, Max: 2}},
})

// storeKey stores the test key in the fake and returns its fingerprint, for orders.
func storeKey(t *testing.T, c *client.Client) []string {
	t.Helper()
	k, err := c.CreateSSHKey(t.Context(), "me", testKey)
	if err != nil {
		t.Fatal(err)
	}
	return []string{k.Fingerprint}
}

func TestOrderDeliversAServer(t *testing.T) {
	c := newClient(t, ax42, WithServers(Server{Number: 1}))
	ctx := t.Context()
	keys := storeKey(t, c)

	if tx, err := c.OrderServer(ctx, &client.Order{ProductID: "AX42-1", Location: "HEL1", AuthorizedKeys: keys, Test: true}); err != nil ||
		tx.Status != client.TransactionCancelled {
		t.Fatalf("test order = %+v, %v; want it cancelled", tx, err)
	}
	tx, err := c.OrderServer(ctx, &client.Order{
		ProductID: "AX42-1", Location: "HEL1", Addons: []string{"primary_ipv4"}, AuthorizedKeys: keys,
	})
	if err != nil || tx.Status != client.TransactionInProcess || tx.ServerNumber != nil {
		t.Fatalf("OrderServer() = %+v, %v", tx, err)
	}
	if orders, err := c.ServerTransactions(ctx, client.StandardOrder); err != nil || len(orders) != 1 {
		t.Errorf("ServerTransactions() = %+v, %v; want only the real order", orders, err)
	}
	tx, err = c.WaitServerOrder(ctx, client.StandardOrder, tx.ID)
	if err != nil || tx.Status != client.TransactionReady {
		t.Fatalf("WaitServerOrder() = %+v, %v", tx, err)
	}
	srv, err := c.Server(ctx, *tx.ServerNumber)
	if err != nil || srv == nil || srv.Product != "AX42" || srv.Datacenter != "HEL1-DC1" || srv.IPv4 == nil {
		t.Fatalf("delivered server = %+v, %v", srv, err)
	}

	if err := c.CancelIP(ctx, *srv.IPv4); err != nil {
		t.Fatal(err)
	}
	if srv, err := c.Server(ctx, srv.Number); err != nil || srv.IPv4 != nil || srv.IPs != nil {
		t.Errorf("server after cancelling its IPv4 = %+v, %v", srv, err)
	}
	if err := c.CancelIP(ctx, "192.0.2.250"); !client.IsNotFound(err) {
		t.Errorf("CancelIP() of an unknown address = %v, want 404", err)
	}
}

func TestOrderChecksTheCatalogAndKeys(t *testing.T) {
	c := newClient(t, ax42)
	keys := storeKey(t, c)
	for _, o := range []client.Order{
		{ProductID: "AX42-2", Location: "FSN1", AuthorizedKeys: keys},
		{ProductID: "AX42-1", AuthorizedKeys: keys}, // offered at two locations
		{ProductID: "AX42-1", Location: "NBG1", AuthorizedKeys: keys},
		{ProductID: "AX42-1", Location: "FSN1", Addons: []string{"primary_ipv6"}, AuthorizedKeys: keys},
		{ProductID: "AX42-1", Location: "FSN1", Addons: []string{"primary_ipv4", "primary_ipv4"}, AuthorizedKeys: keys},
		{ProductID: "Dell PowerEdge R470 DX154-1", Addons: []string{"primary_ipv4"}, AuthorizedKeys: keys}, // needs it twice
		{ProductID: "AX42-1", Location: "FSN1"},
		{ProductID: "AX42-1", Location: "FSN1", AuthorizedKeys: []string{"00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"}},
	} {
		if _, err := c.OrderServer(t.Context(), &o); !client.IsAPIError(err) {
			t.Errorf("OrderServer(%+v) error = %v, want INVALID_INPUT", o, err)
		}
	}
	twice := client.Order{ProductID: "Dell PowerEdge R470 DX154-1", Addons: []string{"primary_ipv4", "primary_ipv4"}, AuthorizedKeys: keys}
	if _, err := c.OrderServer(t.Context(), &twice); err != nil {
		t.Errorf("OrderServer(%+v) = %v", twice, err)
	}
}

var lot7 = WithAuctionLots(
	AuctionLot{ID: 7, Name: "SB", Datacenter: "FSN1-DC8", Addons: []Addon{{ID: "primary_ipv4", Max: 1}}},
)

func TestAuctionOrderChecksTheLotAndKeys(t *testing.T) {
	c := newClient(t, lot7)
	keys := storeKey(t, c)
	if lots, err := c.AuctionLots(t.Context()); err != nil || len(lots) != 1 || lots[0].ID != "7" {
		t.Errorf("AuctionLots() = %+v, %v", lots, err)
	}
	if lot, err := c.AuctionLot(t.Context(), "8"); lot != nil || err != nil {
		t.Errorf("AuctionLot(8) = %+v, %v; want none", lot, err)
	}
	for _, o := range []client.Order{
		{Kind: client.AuctionOrder, ProductID: "8", AuthorizedKeys: keys},
		{Kind: client.AuctionOrder, ProductID: "7", Addons: []string{"primary_ipv6"}, AuthorizedKeys: keys},
		{Kind: client.AuctionOrder, ProductID: "7"},
	} {
		if _, err := c.OrderServer(t.Context(), &o); !client.IsAPIError(err) {
			t.Errorf("OrderServer(%+v) error = %v, want INVALID_INPUT", o, err)
		}
	}
}

func TestAuctionOrderSellsTheLot(t *testing.T) {
	c := newClient(t, lot7)
	ctx := t.Context()
	order := client.Order{Kind: client.AuctionOrder, ProductID: "7", Addons: []string{"primary_ipv4"}, AuthorizedKeys: storeKey(t, c)}

	test := order
	test.Test = true
	if tx, err := c.OrderServer(ctx, &test); err != nil || tx.Status != client.TransactionCancelled {
		t.Fatalf("test order = %+v, %v; want it cancelled", tx, err)
	}
	tx, err := c.OrderServer(ctx, &order)
	if err != nil || tx.Product.ID != "7" {
		t.Fatalf("OrderServer() = %+v, %v", tx, err)
	}
	if lot, err := c.AuctionLot(ctx, "7"); lot != nil || err != nil {
		t.Errorf("AuctionLot(7) once sold = %+v, %v; want none", lot, err)
	}
	if orders, err := c.ServerTransactions(ctx, client.StandardOrder); err != nil || len(orders) != 0 {
		t.Errorf("standard orders = %+v, %v; want none", orders, err)
	}
	tx, err = c.WaitServerOrder(ctx, client.AuctionOrder, tx.ID)
	if err != nil || tx.Status != client.TransactionReady {
		t.Fatalf("WaitServerOrder() = %+v, %v", tx, err)
	}
	srv, err := c.Server(ctx, *tx.ServerNumber)
	if err != nil || srv == nil || srv.Product != "Server Auction" || srv.Datacenter != "FSN1-DC8" || srv.IPv4 == nil {
		t.Errorf("delivered server = %+v, %v", srv, err)
	}
}

func TestRenameAndCancel(t *testing.T) {
	c := newClient(t, WithServers(Server{Number: 1, Name: "a"}, Server{Number: 2}))
	ctx := t.Context()

	if srv, err := c.RenameServer(ctx, 1, "b"); err != nil || srv.Name != "b" {
		t.Errorf("RenameServer() = %+v, %v", srv, err)
	}
	if _, err := c.RenameServer(ctx, 3, "b"); !client.IsNotFound(err) {
		t.Errorf("RenameServer() of a missing server = %v, want 404", err)
	}

	for _, refused := range []struct {
		date    string
		reserve bool
	}{{"2000-01-01", false}, {"now", true}} {
		if err := c.CancelServer(ctx, 1, refused.date, refused.reserve); !client.IsAPIError(err) {
			t.Errorf("CancelServer(%s, %v) = %v, want an API error", refused.date, refused.reserve, err)
		}
	}
	later := time.Now().AddDate(0, 1, 0).Format(time.DateOnly)
	if err := c.CancelServer(ctx, 1, later, false); err != nil {
		t.Fatal(err)
	}
	if cl, err := c.ServerCancellation(ctx, 1); err != nil || !cl.Cancelled {
		t.Errorf("ServerCancellation() = %+v, %v; want cancelled", cl, err)
	}
	if err := c.CancelServer(ctx, 1, later, false); !client.IsAPIError(err) {
		t.Errorf("cancelling twice = %v, want a conflict", err)
	}

	if err := c.CancelServer(ctx, 2, "now", false); err != nil {
		t.Fatal(err)
	}
	if srv, err := c.Server(ctx, 2); srv != nil || err != nil {
		t.Errorf("Server() after cancelling now = %+v, %v; want none", srv, err)
	}
}
