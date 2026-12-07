package fake

import (
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"slices"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

type rdnsEntry struct {
	IP  string `json:"ip"`
	PTR string `json:"ptr"`
}

// rdns holds the reverse DNS entries of the addresses of the servers: the main IPv4 address
// and the IPv6 subnet (a /64) of each. A main address starts with the PTR Hetzner sets up;
// changed entries are kept by address, a deleted one as "".
type rdns struct {
	*servers
	ptrs map[netip.Addr]string
}

func (s *servers) registerRDNS(mux *http.ServeMux) {
	d := &rdns{servers: s, ptrs: map[netip.Addr]string{}}
	mux.HandleFunc("GET /rdns", d.list)
	mux.HandleFunc("GET /rdns/{ip}", d.serve(d.get))
	mux.HandleFunc("POST /rdns/{ip}", d.serve(d.set))
	mux.HandleFunc("DELETE /rdns/{ip}", d.serve(func(w http.ResponseWriter, _ *http.Request, a netip.Addr) {
		d.ptrs[a] = ""
		w.WriteHeader(http.StatusOK)
	}))
}

// entry returns the entry of an address of the account, and whether it has one.
func (d *rdns) entry(a netip.Addr) (rdnsEntry, bool) {
	ptr, set := d.ptrs[a]
	if !set && a.Is4() {
		ptr = hetznerPTR(a)
	}
	return rdnsEntry{IP: a.String(), PTR: ptr}, ptr != ""
}

// serve answers for the address of the request, if it is one of the account.
func (d *rdns) serve(answer func(http.ResponseWriter, *http.Request, netip.Addr)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		a, err := netip.ParseAddr(r.PathValue("ip"))
		if err != nil || !d.ownsAddr(a) {
			api.WriteError(w, http.StatusNotFound, "IP_NOT_FOUND", fmt.Sprintf("The IP address %s was not found", r.PathValue("ip")))
			return
		}
		answer(w, r, a)
	}
}

func (d *rdns) list(w http.ResponseWriter, _ *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	addrs := slices.Collect(maps.Keys(d.ptrs))
	for i := range d.servers.list {
		if a, ok := d.servers.list[i].mainIPv4(); ok {
			addrs = append(addrs, a)
		}
	}
	slices.SortFunc(addrs, netip.Addr.Compare)
	var entries []rdnsEntry
	for _, a := range slices.Compact(addrs) {
		if e, ok := d.entry(a); ok && d.ownsAddr(a) {
			entries = append(entries, e)
		}
	}
	writeList(w, "rdns", entries, "NOT_FOUND", "No reverse DNS entries found")
}

func (d *rdns) get(w http.ResponseWriter, _ *http.Request, a netip.Addr) {
	e, ok := d.entry(a)
	if !ok {
		api.WriteError(w, http.StatusNotFound, "RDNS_NOT_FOUND", "The IP address "+e.IP+" has no reverse DNS entry yet")
		return
	}
	api.WriteJSON(w, http.StatusOK, envelope("rdns", &e))
}

// set creates or updates an entry: 201 for a new one.
func (d *rdns) set(w http.ResponseWriter, r *http.Request, a netip.Addr) {
	status := http.StatusOK
	if _, existed := d.entry(a); !existed {
		status = http.StatusCreated
	}
	d.ptrs[a] = r.PostFormValue("ptr")
	e, _ := d.entry(a)
	api.WriteJSON(w, status, envelope("rdns", &e))
}

// ownsAddr reports whether an address is the main IPv4 address of a server, or in its IPv6 subnet.
func (s *servers) ownsAddr(a netip.Addr) bool {
	return slices.ContainsFunc(s.list, func(srv Server) bool {
		main, ok := srv.mainIPv4()
		subnet, err := netip.ParsePrefix(srv.IPv6Net + "/64")
		return ok && main == a || err == nil && subnet.Contains(a)
	})
}

// mainIPv4 returns the main IPv4 address of a server, if it has one.
func (srv *Server) mainIPv4() (netip.Addr, bool) {
	if srv.IPv4 == nil {
		return netip.Addr{}, false
	}
	a, err := netip.ParseAddr(*srv.IPv4)
	return a, err == nil
}

// hetznerPTR is the PTR Hetzner sets up for an IPv4 address.
func hetznerPTR(a netip.Addr) string {
	b := a.As4()
	return fmt.Sprintf("static.%d.%d.%d.%d.clients.your-server.de", b[3], b[2], b[1], b[0])
}
