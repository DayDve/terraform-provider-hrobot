package fake

import (
	"cmp"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

// rescueSystem is the image of a server delivered without one.
const rescueSystem = "Rescue system"

type transaction struct {
	ID            string   `json:"id"`
	Date          string   `json:"date"`
	Status        string   `json:"status"`
	ServerNumber  *int     `json:"server_number"`
	ServerIP      *string  `json:"server_ip"`
	AuthorizedKey []any    `json:"authorized_key"`
	HostKey       []any    `json:"host_key"`
	Comment       *string  `json:"comment"`
	Product       any      `json:"product"`
	Addons        []string `json:"addons"`

	reads  int
	market bool   // an auction order
	server Server // the server to deliver: its product, datacenter and traffic
}

type transactionProduct struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description []string `json:"description"`
	Traffic     string   `json:"traffic"`
	Dist        *string  `json:"dist"`
	Lang        *string  `json:"lang"`
	Location    string   `json:"location"`
}

type marketTransactionProduct struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Traffic    string `json:"traffic"`
	Dist       string `json:"dist"`
	Datacenter string `json:"datacenter"`
}

func (s *servers) listOrders(market bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		orders := slices.DeleteFunc(slices.Clone(s.orders), func(t *transaction) bool { return t.market != market })
		writeList(w, "transaction", orders, "NOT_FOUND", "No transactions found")
	}
}

// order accepts an order for a product of the catalog.
func (s *servers) order(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.products, func(p Product) bool { return p.ID == r.PostFormValue("product_id") })
	if i < 0 {
		writeInvalid(w, "product_id")
		return
	}
	p := s.products[i]
	location := r.PostFormValue("location")
	if location == "" && len(p.Locations) == 1 {
		location = p.Locations[0]
	}
	dist := r.PostFormValue("dist")
	if field := s.invalidOrder(r, p.Addons, slices.Contains(p.Locations, location),
		dist == "" || slices.Contains(p.Dists, dist)); field != "" {
		writeInvalid(w, field)
		return
	}
	s.place(w, r, &transaction{
		Product: transactionProduct{
			ID: p.ID, Name: p.Name, Description: p.Description, Traffic: p.Traffic, Location: location,
			Dist: new(cmp.Or(dist, rescueSystem)), Lang: new("en"),
		},
		server: Server{Product: variant.ReplaceAllString(p.ID, ""), DC: location + "-DC1", Traffic: p.Traffic, ResetTypes: p.ResetTypes},
	})
}

// variant matches the suffix of a product ID that the server product name lacks.
var variant = regexp.MustCompile(`-\d+$`)

// marketOrder accepts an order for a lot of the server auction; a placed order sells the lot.
func (s *servers) marketOrder(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.lots, func(l AuctionLot) bool { return strconv.Itoa(l.ID) == r.PostFormValue("product_id") })
	if i < 0 {
		writeInvalid(w, "product_id")
		return
	}
	l := s.lots[i]
	if field := s.invalidOrder(r, l.Addons, true, r.PostFormValue("dist") == ""); field != "" {
		writeInvalid(w, field)
		return
	}
	placed := s.place(w, r, &transaction{
		market:  true,
		Product: marketTransactionProduct{ID: l.ID, Name: l.Name, Traffic: l.Traffic, Dist: rescueSystem, Datacenter: l.Datacenter},
		server:  Server{Product: "Server Auction", DC: l.Datacenter, Traffic: l.Traffic, ResetTypes: l.ResetTypes},
	})
	if placed {
		s.lots = slices.Delete(s.lots, i, i+1)
	}
}

// invalidOrder returns the first parameter of an order that is not offered.
func (s *servers) invalidOrder(r *http.Request, addons []Addon, locationOffered, distOffered bool) string {
	switch {
	case !locationOffered:
		return "location"
	case !validAddons(addons, r.PostForm["addon[]"]):
		return "addon"
	case !distOffered:
		return "dist"
	case !s.keys.haveAll(r.PostForm["authorized_key[]"]):
		return "authorized_key"
	}
	return ""
}

// validAddons reports whether the ordered addons are offered with the product, each as
// often as the product needs it: some take an addon twice.
func validAddons(offered []Addon, ordered []string) bool {
	for _, a := range offered {
		n := 0
		for _, id := range ordered {
			if id == a.ID {
				n++
			}
		}
		if n < a.Min || n > a.Max {
			return false
		}
	}
	return !slices.ContainsFunc(ordered, func(id string) bool {
		return !slices.ContainsFunc(offered, func(a Addon) bool { return a.ID == id })
	})
}

// place answers an order that offers what it names and reports whether it was placed:
// test orders are not kept.
func (s *servers) place(w http.ResponseWriter, r *http.Request, t *transaction) bool {
	if len(r.PostForm["authorized_key[]"]) == 0 { // the fake takes no password
		writeMissing(w, "authorized_key")
		return false
	}
	now := time.Now()
	t.ID = fmt.Sprintf("B%s-%d", now.Format("20060102"), len(s.orders)+1)
	t.Date, t.Status = now.Format(time.RFC3339), "in process"
	t.AuthorizedKey, t.HostKey, t.Addons = []any{}, []any{}, orEmpty(r.PostForm["addon[]"])
	placed := r.PostFormValue("test") != "true"
	if placed {
		s.orders = append(s.orders, t)
	} else {
		t.Status = "cancelled" // as Robot answers a test order
	}
	api.WriteJSON(w, http.StatusCreated, envelope("transaction", t))
	return placed
}

// getOrder answers with an order, delivering the server on the configured read.
func (s *servers) getOrder(market bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		i := slices.IndexFunc(s.orders, func(t *transaction) bool { return t.ID == r.PathValue("id") && t.market == market })
		if i < 0 {
			api.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Transaction not found")
			return
		}
		t := s.orders[i]
		t.reads++
		if t.Status == "in process" && t.reads >= s.deliveryAfter {
			s.deliver(t)
		}
		api.WriteJSON(w, http.StatusOK, envelope("transaction", t))
	}
}

func (s *servers) deliver(t *transaction) {
	srv := t.server
	srv.Number = s.next
	s.next++
	v6 := fmt.Sprintf("2001:db8:%x::", srv.Number)
	srv.Status = statusReady
	srv.PaidUntil = time.Now().AddDate(0, 1, 0).Format(time.DateOnly)
	srv.IPv6Net, srv.Subnets = v6, []Subnet{{IP: v6, Mask: "64"}}
	if slices.Contains(t.Addons, "primary_ipv4") {
		ip := fmt.Sprintf("192.0.2.%d", srv.Number%254+1)
		srv.IPv4, srv.IPs = &ip, []string{ip}
	}
	s.list = append(s.list, srv) // numbers grow, so the list stays sorted
	t.Status, t.ServerNumber, t.ServerIP = statusReady, &srv.Number, srv.IPv4
}
