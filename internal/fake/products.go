// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

// Product is a standard product in the fake catalog, as Robot lists it.
type Product struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description []string `json:"description"`
	Traffic     string   `json:"traffic"`
	Dists       []string `json:"dist"`
	Locations   []string `json:"location"`
	Addons      []Addon  `json:"orderable_addons"`
	// ResetTypes of the servers delivered; sw, hw and man when nil.
	ResetTypes []string `json:"-"`
}

// Addon is something that can be ordered with a product.
type Addon struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Min  int    `json:"min"`
	Max  int    `json:"max"`
}

// WithProducts starts the fake with the given catalog of standard products.
func WithProducts(products ...Product) Option {
	return func(o *options) { o.products = append(o.products, products...) }
}

func (s *servers) listProducts(w http.ResponseWriter, _ *http.Request) {
	writeList(w, "product", s.products, "NOT_FOUND", "No products found") // never changed
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// AuctionLot is a server of the fake server auction. Like Robot, the fake offers it only
// with the rescue system.
type AuctionLot struct {
	ID         int      `json:"id"`
	Name       string   `json:"name"`
	Traffic    string   `json:"traffic"`
	Dists      []string `json:"dist"`
	Datacenter string   `json:"datacenter"`
	Addons     []Addon  `json:"orderable_addons"`
	// ResetTypes of the server delivered; sw, hw and man when nil.
	ResetTypes []string `json:"-"`
}

// WithAuctionLots starts the fake with the given lots in the server auction.
func WithAuctionLots(lots ...AuctionLot) Option {
	return func(o *options) { o.lots = append(o.lots, lots...) }
}

func (s *servers) listLots(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeList(w, "product", s.lots, "NOT_FOUND", "No products found")
}

func (s *servers) getLot(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.lots, func(l AuctionLot) bool { return strconv.Itoa(l.ID) == r.PathValue("id") })
	if i < 0 {
		api.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Product not found")
		return
	}
	api.WriteJSON(w, http.StatusOK, envelope("product", &s.lots[i]))
}
