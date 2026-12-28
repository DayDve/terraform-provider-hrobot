// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

// Server is a server in the fake, as Robot lists it.
type Server struct {
	IPv4      *string  `json:"server_ip"`
	IPv6Net   string   `json:"server_ipv6_net"`
	Number    int      `json:"server_number"`
	Name      string   `json:"server_name"`
	Product   string   `json:"product"`
	DC        string   `json:"dc"`
	Traffic   string   `json:"traffic"`
	Status    string   `json:"status"`
	Cancelled bool     `json:"cancelled"`
	PaidUntil string   `json:"paid_until"`
	IPs       []string `json:"ip"`
	Subnets   []Subnet `json:"subnet"`
	// ResetTypes the server offers; sw, hw and man when nil.
	ResetTypes []string `json:"-"`
	// VSwitchFails makes the server fail to join a vSwitch.
	VSwitchFails bool `json:"-"`
	// Firewall of the server; nil for the one Robot sets up.
	Firewall *Firewall `json:"-"`

	cancellationDate *string
	linux            *string // the image armed for the next boot
	rescue           bool    // whether the rescue system is armed for the next boot
	booting          int     // reads of a boot job left until a reset server has taken it
	installs         int     // images installed by Robot
	installed        *string // the last image installed by Robot
}

// Subnet is a subnet routed to a server.
type Subnet struct {
	IP   string `json:"ip"`
	Mask string `json:"mask"`
}

// WithServers starts the fake with the given servers. Nil IPs and Subnets are sent as null,
// as Robot does.
func WithServers(servers ...Server) Option {
	return func(o *options) { o.servers = append(o.servers, servers...) }
}

// WithDeliveryAfter sets after how many reads (2 by default, so that waiting is exercised)
// what Robot works on is done: an ordered server is ready, a reset server takes its boot
// jobs, a server joins or leaves a vSwitch, a firewall change is applied.
func WithDeliveryAfter(reads int) Option {
	return func(o *options) { o.deliveryAfter = reads }
}

// servers is the fake account: its servers and everything that hangs on them (orders, boot
// jobs, vSwitches, firewalls, reverse DNS), behind one lock.
type servers struct {
	mu            sync.Mutex
	list          []Server // by number
	next          int      // number of the next delivered server
	products      []Product
	lots          []AuctionLot // unsold
	orders        []*transaction
	deliveryAfter int
	keys          *keys // the keys an order may name
	vswitches     []*vswitch
	nextVSwitch   int // ID of the last vSwitch created
}

func registerServers(mux *http.ServeMux, o *options, k *keys) {
	s := &servers{
		keys:          k,
		list:          slices.SortedFunc(slices.Values(o.servers), func(a, b Server) int { return cmp.Compare(a.Number, b.Number) }),
		next:          1000,
		products:      o.products,
		lots:          slices.Clone(o.lots),
		deliveryAfter: cmp.Or(o.deliveryAfter, 2),
	}
	if n := len(s.list); n > 0 {
		s.next = max(s.next, s.list[n-1].Number+1)
	}
	for i := range s.products { // Robot sends empty lists, never null
		p := &s.products[i]
		p.Description, p.Dists, p.Locations, p.Addons = orEmpty(p.Description), orEmpty(p.Dists), orEmpty(p.Locations), orEmpty(p.Addons)
	}
	for i := range s.lots {
		s.lots[i].Dists, s.lots[i].Addons = []string{rescueSystem}, orEmpty(s.lots[i].Addons)
	}
	mux.HandleFunc("GET /server", s.listServers)
	mux.HandleFunc("POST /server/{number}", s.rename)
	mux.HandleFunc("GET /server/{number}/cancellation", s.serve(writeCancellation))
	mux.HandleFunc("POST /server/{number}/cancellation", s.cancel)
	mux.HandleFunc("POST /ip/{ip}/cancellation", s.cancelIP)
	mux.HandleFunc("GET /boot/{number}/linux", s.serve(booted(writeLinux)))
	mux.HandleFunc("POST /boot/{number}/linux", s.armLinux)
	mux.HandleFunc("GET /boot/{number}/linux/last", s.serve(writeLastLinux))
	mux.HandleFunc("DELETE /boot/{number}/linux", s.serve(func(w http.ResponseWriter, srv *Server) {
		srv.linux = nil
		writeLinux(w, srv)
	}))
	mux.HandleFunc("GET /boot/{number}/rescue", s.serve(booted(writeRescue)))
	mux.HandleFunc("POST /boot/{number}/rescue", s.armRescue)
	mux.HandleFunc("DELETE /boot/{number}/rescue", s.serve(func(w http.ResponseWriter, srv *Server) {
		srv.rescue = false
		writeRescue(w, srv)
	}))
	mux.HandleFunc("GET /reset/{number}", s.serve(writeResetTypes))
	mux.HandleFunc("POST /reset/{number}", s.reset)
	mux.HandleFunc("GET /order/server/product", s.listProducts)
	mux.HandleFunc("GET /order/server/transaction", s.listOrders(false))
	mux.HandleFunc("POST /order/server/transaction", s.order)
	mux.HandleFunc("GET /order/server/transaction/{id}", s.getOrder(false))
	mux.HandleFunc("GET /order/server_market/product", s.listLots)
	mux.HandleFunc("GET /order/server_market/product/{id}", s.getLot)
	mux.HandleFunc("GET /order/server_market/transaction", s.listOrders(true))
	mux.HandleFunc("POST /order/server_market/transaction", s.marketOrder)
	mux.HandleFunc("GET /order/server_market/transaction/{id}", s.getOrder(true))
	s.registerVSwitches(mux, o.vswitches)
	s.registerFirewalls(mux)
	s.registerRDNS(mux)
}

func (s *servers) listServers(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeList(w, "server", s.list, "SERVER_NOT_FOUND", "No server found")
}

func (s *servers) rename(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if srv := s.find(w, r); srv != nil {
		srv.Name = r.PostFormValue("server_name")
		api.WriteJSON(w, http.StatusOK, envelope("server", srv))
	}
}

type cancellation struct {
	ServerNumber        int     `json:"server_number"`
	EarliestDate        string  `json:"earliest_cancellation_date"`
	Cancelled           bool    `json:"cancelled"`
	ReservationPossible bool    `json:"reservation_possible"`
	Reserved            bool    `json:"reserved"`
	CancellationDate    *string `json:"cancellation_date"`
}

// cancelNow is the cancellation date that cancels at once.
const cancelNow = "now"

// statusReady is the status of a delivered server, a completed order and a server in a vSwitch.
const statusReady = "ready"

// statusInProcess is the status of an order or a firewall Robot works on.
const statusInProcess = "in process"

// earliestCancellation is today: the fake has no minimum contract periods.
func earliestCancellation() string {
	return time.Now().Format(time.DateOnly)
}

func writeCancellation(w http.ResponseWriter, srv *Server) {
	api.WriteJSON(w, http.StatusOK, envelope("cancellation", &cancellation{
		ServerNumber:     srv.Number,
		EarliestDate:     earliestCancellation(),
		Cancelled:        srv.Cancelled,
		CancellationDate: srv.cancellationDate,
	}))
}

// cancel cancels a server; cancelled "now", it is gone at once. Reservations are never possible.
func (s *servers) cancel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv := s.find(w, r)
	date := r.PostFormValue("cancellation_date")
	switch {
	case srv == nil:
		return
	case srv.Cancelled:
		api.WriteError(w, http.StatusConflict, "CONFLICT", "The server is already cancelled")
		return
	case formTrue(r, "reserve_location"):
		api.WriteError(w, http.StatusConflict, "SERVER_CANCELLATION_RESERVE_LOCATION_FALSE_ONLY",
			"It is not possible to reserve the location. Remove parameter reserve_location or set value to 'false'")
		return
	case date != cancelNow && date < earliestCancellation():
		writeInvalid(w, "cancellation_date")
		return
	}
	srv.Cancelled = true
	srv.cancellationDate = &date
	writeCancellation(w, srv)
	if date == cancelNow {
		s.list = slices.DeleteFunc(s.list, func(x Server) bool { return x.Number == srv.Number })
	}
}

// find returns the server of the request, or answers that there is none.
func (s *servers) find(w http.ResponseWriter, r *http.Request) *Server {
	number := atoi(r.PathValue("number")) // an integer, checked by the validator
	srv := s.server(number)
	if srv == nil {
		api.WriteError(w, http.StatusNotFound, "SERVER_NOT_FOUND", fmt.Sprintf("Server with id %d not found", number))
	}
	return srv
}
