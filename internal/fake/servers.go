package fake

import (
	"cmp"
	"net/http"
	"slices"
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

// registerServers serves /server. The servers do not change until ordering is supported.
func registerServers(mux *http.ServeMux, servers []Server) {
	sorted := slices.SortedFunc(slices.Values(servers), func(a, b Server) int { return cmp.Compare(a.Number, b.Number) })
	mux.HandleFunc("GET /server", func(w http.ResponseWriter, _ *http.Request) {
		writeList(w, "server", sorted, "SERVER_NOT_FOUND", "No server found")
	})
}
