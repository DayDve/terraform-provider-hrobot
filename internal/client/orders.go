package client

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const defaultPollInterval = 30 * time.Second

// rescueSystem is the image of an order without one: the server is delivered in the rescue system.
const rescueSystem = "Rescue system"

// Transaction states.
const (
	TransactionInProcess = "in process"
	TransactionReady     = "ready"
	TransactionCancelled = "cancelled"
)

// Transaction is a server order.
type Transaction struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// ServerNumber is set once the order is ready.
	ServerNumber *int               `json:"server_number"`
	Product      TransactionProduct `json:"product"`
	Addons       []string           `json:"addons"`
}

// TransactionProduct is what was ordered.
type TransactionProduct struct {
	ID ProductID `json:"id"`
	// Location is null for auction orders.
	Location *string `json:"location"`
	// Dist is the image ordered, "Rescue system" without one.
	Dist *string `json:"dist"`
}

// ProductID is a product variant, or an auction lot that the API sends as a number.
type ProductID string

// UnmarshalJSON accepts a string or a number.
func (p *ProductID) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] != '"' {
		var n json.Number
		err := json.Unmarshal(data, &n)
		*p = ProductID(n)
		return err
	}
	return json.Unmarshal(data, (*string)(p))
}

// OrderKind tells standard orders from auction ones: they have endpoints of their own.
type OrderKind int

// Order kinds.
const (
	StandardOrder OrderKind = iota // /order/server
	AuctionOrder                   // /order/server_market
)

func (k OrderKind) transactions() string {
	if k == AuctionOrder {
		return "/order/server_market/transaction"
	}
	return "/order/server/transaction"
}

// Order describes a server to order.
type Order struct {
	Kind OrderKind
	// ProductID is a product variant, or the ID of an auction lot.
	ProductID string
	// Location may be empty for products offered at one location only.
	Location string
	// Addons without primary_ipv4 order an IPv6-only server.
	Addons []string
	// AuthorizedKeys are fingerprints of keys stored in Robot; Robot requires one.
	AuthorizedKeys []string
	// Dist is the image to install; without one the server is delivered in the rescue system.
	Dist string
	// Test validates the order without placing it.
	Test bool
}

func (o *Order) form() url.Values {
	form := url.Values{"product_id": {o.ProductID}}
	if o.Location != "" {
		form.Set("location", o.Location)
	}
	for _, a := range o.Addons {
		form.Add("addon[]", a)
	}
	for _, k := range o.AuthorizedKeys {
		form.Add("authorized_key[]", k)
	}
	if o.Dist != "" {
		form.Set("dist", o.Dist)
		form.Set("lang", lang)
	}
	if o.Test {
		form.Set("test", "true")
	}
	return form
}

// matches reports whether a transaction may be the result of the order.
func (o *Order) matches(t *Transaction) bool {
	return string(t.Product.ID) == o.ProductID &&
		(o.Location == "" || t.Product.Location != nil && *t.Product.Location == o.Location) &&
		slices.Equal(slices.Sorted(slices.Values(o.Addons)), slices.Sorted(slices.Values(t.Addons))) &&
		(t.Product.Dist == nil || *t.Product.Dist == cmp.Or(o.Dist, rescueSystem))
}

// OrderServer orders a server and returns the accepted order. Orders are sent one at a
// time: an order that fails without an answer from the API is never repeated, it is
// looked up among the orders that were not there before it was sent.
func (c *Client) OrderServer(ctx context.Context, o *Order) (Transaction, error) {
	c.orderMu.Lock()
	defer c.orderMu.Unlock()

	before, err := c.ServerTransactions(ctx, o.Kind)
	if err != nil {
		return Transaction{}, fmt.Errorf("listing the orders before ordering: %w", err)
	}
	t, err := call[Transaction](ctx, c, http.MethodPost, o.Kind.transactions(), o.form(), "transaction")
	if err == nil || IsAPIError(err) || o.Test {
		return t, err
	}
	// The outcome must be settled even if the order was interrupted.
	return c.findOrder(context.WithoutCancel(ctx), o, before, err)
}

// findOrder looks for the order that failed with orderErr among the new orders.
func (c *Client) findOrder(ctx context.Context, o *Order, before []Transaction, orderErr error) (Transaction, error) {
	after, err := c.ServerTransactions(ctx, o.Kind)
	if err != nil {
		return Transaction{}, fmt.Errorf("%w; whether the server was ordered is unknown, listing the orders failed: %w", orderErr, err)
	}
	var found []Transaction
	for i := range after {
		t := &after[i]
		known := slices.ContainsFunc(before, func(b Transaction) bool { return b.ID == t.ID })
		if !known && o.matches(t) {
			found = append(found, *t)
		}
	}
	switch len(found) {
	case 0:
		return Transaction{}, fmt.Errorf("%w; no server was ordered", orderErr)
	case 1:
		return found[0], nil
	default:
		ids := make([]string, len(found))
		for i, t := range found {
			ids[i] = t.ID
		}
		return Transaction{}, fmt.Errorf("%w; several matching orders appeared meanwhile, the order is one of: %s",
			orderErr, strings.Join(ids, ", "))
	}
}

// ServerTransactions lists the server orders of a kind of the last 30 days.
func (c *Client) ServerTransactions(ctx context.Context, kind OrderKind) ([]Transaction, error) {
	return list[Transaction](ctx, c, kind.transactions(), "transaction")
}

// ServerTransaction returns a server order.
func (c *Client) ServerTransaction(ctx context.Context, kind OrderKind, id string) (Transaction, error) {
	t, err := get[Transaction](ctx, c, kind.transactions()+"/"+url.PathEscape(id), "transaction")
	if err == nil && t.Status == TransactionReady {
		c.serverCache.drop() // the new server is missing from a list loaded before
	}
	return t, err
}

// WaitServerOrder polls a server order until it is ready, with its server number, or
// cancelled. It stops with the context: delivery may take days.
func (c *Client) WaitServerOrder(ctx context.Context, kind OrderKind, id string) (Transaction, error) {
	for {
		t, err := c.ServerTransaction(ctx, kind, id)
		if err != nil || t.Status == TransactionReady && t.ServerNumber != nil || t.Status == TransactionCancelled {
			return t, err
		}
		if err := sleep(ctx, c.pollInterval); err != nil {
			return t, fmt.Errorf("waiting for order %s: %w", id, err)
		}
	}
}
