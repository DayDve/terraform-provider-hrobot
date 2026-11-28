package fake

import (
	"cmp"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

type transaction struct {
	ID            string             `json:"id"`
	Date          string             `json:"date"`
	Status        string             `json:"status"`
	ServerNumber  *int               `json:"server_number"`
	ServerIP      *string            `json:"server_ip"`
	AuthorizedKey []any              `json:"authorized_key"`
	HostKey       []any              `json:"host_key"`
	Comment       *string            `json:"comment"`
	Product       transactionProduct `json:"product"`
	Addons        []string           `json:"addons"`

	reads int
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

func (s *servers) listOrders(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeList(w, "transaction", s.orders, "NOT_FOUND", "No transactions found")
}

// order accepts an order for a product of the catalog; test orders are not kept.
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
	if field := s.invalidOrder(&p, r, location); field != "" {
		writeInvalid(w, field)
		return
	}
	if len(r.PostForm["authorized_key[]"]) == 0 { // the fake takes no password
		writeMissing(w, "authorized_key")
		return
	}

	now := time.Now()
	dist := cmp.Or(r.PostFormValue("dist"), "Rescue system")
	t := &transaction{
		ID:            fmt.Sprintf("B%s-%d", now.Format("20060102"), len(s.orders)+1),
		Date:          now.Format(time.RFC3339),
		Status:        "in process",
		AuthorizedKey: []any{},
		HostKey:       []any{},
		Product: transactionProduct{
			ID: p.ID, Name: p.Name, Description: p.Description, Traffic: p.Traffic, Location: location, Dist: &dist, Lang: new("en"),
		},
		Addons: orEmpty(r.PostForm["addon[]"]),
	}
	if r.PostFormValue("test") == "true" {
		t.Status = "cancelled" // as Robot answers a test order
	} else {
		s.orders = append(s.orders, t)
	}
	api.WriteJSON(w, http.StatusCreated, envelope("transaction", t))
}

// invalidOrder returns the first parameter of an order that the product does not offer.
func (s *servers) invalidOrder(p *Product, r *http.Request, location string) string {
	dist := r.PostFormValue("dist")
	switch {
	case !slices.Contains(p.Locations, location):
		return "location"
	case !validAddons(p.Addons, r.PostForm["addon[]"]):
		return "addon"
	case dist != "" && !slices.Contains(p.Dists, dist):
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

// getOrder answers with an order, delivering the server on the configured read.
func (s *servers) getOrder(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.orders, func(t *transaction) bool { return t.ID == r.PathValue("id") })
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

// variant matches the suffix of a product ID that the server product name lacks.
var variant = regexp.MustCompile(`-\d+$`)

func (s *servers) deliver(t *transaction) {
	number := s.next
	s.next++
	v6 := fmt.Sprintf("2001:db8:%x::", number)
	srv := Server{
		Number:    number,
		Product:   variant.ReplaceAllString(t.Product.ID, ""),
		DC:        t.Product.Location + "-DC1",
		Traffic:   t.Product.Traffic,
		Status:    "ready",
		PaidUntil: time.Now().AddDate(0, 1, 0).Format(time.DateOnly),
		IPv6Net:   v6,
		Subnets:   []Subnet{{IP: v6, Mask: "64"}},
	}
	if slices.Contains(t.Addons, "primary_ipv4") {
		ip := fmt.Sprintf("192.0.2.%d", number%254+1)
		srv.IPv4, srv.IPs = &ip, []string{ip}
	}
	s.list = append(s.list, srv) // numbers grow, so the list stays sorted
	t.Status, t.ServerNumber, t.ServerIP = "ready", &srv.Number, srv.IPv4
}
