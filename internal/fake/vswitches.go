// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

// Statuses of a server in a vSwitch, besides statusReady.
const (
	statusProcessing = "processing"
	statusFailed     = "failed"
)

type vswitchSummary struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	VLAN      int    `json:"vlan"`
	Cancelled bool   `json:"cancelled"`
}

type vswitch struct {
	vswitchSummary
	Servers       []*vswitchServer `json:"server"`
	Subnets       []VSwitchNetwork `json:"subnet"`
	CloudNetworks []VSwitchNetwork `json:"cloud_network"`

	locked bool // by the last change: the next one is refused
}

// VSwitch is a vSwitch the fake starts with, without servers.
type VSwitch struct {
	ID            int
	Name          string
	VLAN          int
	Subnets       []VSwitchNetwork
	CloudNetworks []VSwitchNetwork
}

// VSwitchNetwork is a subnet or a cloud network of a vSwitch; only a cloud network has an ID.
type VSwitchNetwork struct {
	ID      int    `json:"id,omitempty"`
	IP      string `json:"ip"`
	Mask    int    `json:"mask"`
	Gateway string `json:"gateway"`
}

// WithVSwitches starts the fake with the given vSwitches.
func WithVSwitches(vswitches ...VSwitch) Option {
	return func(o *options) { o.vswitches = append(o.vswitches, vswitches...) }
}

type vswitchServer struct {
	IPv4    *string `json:"server_ip"`
	IPv6Net string  `json:"server_ipv6_net"`
	Number  int     `json:"server_number"`
	Status  string  `json:"status"`

	reads   int  // reads of the vSwitch left until the server has joined or left
	leaving bool // whether it is leaving
}

func (s *servers) registerVSwitches(mux *http.ServeMux, start []VSwitch) {
	for _, v := range start {
		s.vswitches = append(s.vswitches, &vswitch{
			vswitchSummary: vswitchSummary{ID: v.ID, Name: v.Name, VLAN: v.VLAN},
			Servers:        []*vswitchServer{}, Subnets: orEmpty(v.Subnets), CloudNetworks: orEmpty(v.CloudNetworks),
		})
		s.nextVSwitch = max(s.nextVSwitch, v.ID)
	}
	mux.HandleFunc("GET /vswitch", s.listVSwitches)
	mux.HandleFunc("POST /vswitch", s.createVSwitch)
	mux.HandleFunc("GET /vswitch/{id}", s.getVSwitch)
	mux.HandleFunc("POST /vswitch/{id}", s.vswitchWrite(updateVSwitch))
	mux.HandleFunc("DELETE /vswitch/{id}", s.vswitchWrite(s.cancelVSwitch))
	mux.HandleFunc("POST /vswitch/{id}/server", s.vswitchWrite(s.addVSwitchServers))
	mux.HandleFunc("DELETE /vswitch/{id}/server", s.vswitchWrite(s.removeVSwitchServers))
}

func (s *servers) listVSwitches(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]vswitchSummary, len(s.vswitches))
	for i, v := range s.vswitches {
		list[i] = v.vswitchSummary
	}
	api.WriteJSON(w, http.StatusOK, list)
}

func (s *servers) createVSwitch(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	vlan := atoi(r.PostFormValue("vlan")) // in range, checked by the validator
	s.nextVSwitch++
	v := &vswitch{
		vswitchSummary: vswitchSummary{ID: s.nextVSwitch, Name: r.PostFormValue("name"), VLAN: vlan},
		Servers:        []*vswitchServer{}, Subnets: []VSwitchNetwork{}, CloudNetworks: []VSwitchNetwork{},
	}
	s.vswitches = append(s.vswitches, v)
	api.WriteJSON(w, http.StatusOK, v)
}

// findVSwitch returns the vSwitch of the request, or answers 404. Members whose server is
// gone, or that have left, are dropped first.
func (s *servers) findVSwitch(w http.ResponseWriter, r *http.Request) *vswitch {
	id := atoi(r.PathValue("id")) // an integer, checked by the validator
	i := slices.IndexFunc(s.vswitches, func(v *vswitch) bool { return v.ID == id })
	if i < 0 {
		api.WriteError(w, http.StatusNotFound, "NOT_FOUND", "vswitch not found")
		return nil
	}
	v := s.vswitches[i]
	v.Servers = slices.DeleteFunc(v.Servers, func(m *vswitchServer) bool {
		return s.server(m.Number) == nil || m.leaving && m.reads == 0
	})
	return v
}

// getVSwitch answers with a vSwitch. Reading it advances its members: they join or leave
// on the configured read.
func (s *servers) getVSwitch(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.findVSwitch(w, r)
	if v == nil {
		return
	}
	for _, m := range v.Servers {
		if m.reads == 0 {
			continue
		}
		m.reads--
		switch srv := s.server(m.Number); {
		case m.reads > 0:
		case srv.VSwitchFails:
			m.Status = statusFailed
		default:
			m.Status = statusReady
		}
	}
	v.Servers = slices.DeleteFunc(v.Servers, func(m *vswitchServer) bool { return m.leaving && m.reads == 0 })
	api.WriteJSON(w, http.StatusOK, v)
}

// vswitchWrite serves a write with a form to the vSwitch of the request, refused while the
// last write locks the vSwitch.
func (s *servers) vswitchWrite(write func(http.ResponseWriter, url.Values, *vswitch) bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		v := s.findVSwitch(w, r)
		switch {
		case v == nil:
			return
		case v.locked:
			v.locked = false
			api.WriteError(w, http.StatusConflict, "VSWITCH_IN_PROCESS",
				"There is a update running, therefore the vswitch can not be updated")
			return
		}
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body)) // checked by the validator; Go parses no DELETE forms
		v.locked = write(w, form, v)
	}
}

// updateVSwitch changes what the request sends of the name and the VLAN.
func updateVSwitch(w http.ResponseWriter, form url.Values, v *vswitch) bool {
	if form.Has("name") {
		v.Name = form.Get("name")
	}
	if form.Has("vlan") {
		v.VLAN = atoi(form.Get("vlan"))
	}
	w.WriteHeader(http.StatusCreated)
	return true
}

// cancelVSwitch deletes a vSwitch cancelled now, and marks it cancelled otherwise.
func (s *servers) cancelVSwitch(w http.ResponseWriter, form url.Values, v *vswitch) bool {
	switch {
	case v.Cancelled:
		api.WriteError(w, http.StatusConflict, "CONFLICT", "The vSwitch is already cancelled")
		return false
	case form.Get("cancellation_date") == cancelNow:
		s.vswitches = slices.DeleteFunc(s.vswitches, func(x *vswitch) bool { return x == v })
	default:
		v.Cancelled = true
	}
	return true
}

// addVSwitchServers starts connecting servers of the account, again if they failed or are
// leaving; other members stay as they are.
func (s *servers) addVSwitchServers(w http.ResponseWriter, form url.Values, v *vswitch) bool {
	numbers := form["server[]"]
	for _, n := range numbers {
		if s.server(atoi(n)) == nil {
			api.WriteError(w, http.StatusNotFound, "SERVER_NOT_FOUND", "server \""+n+"\" not found")
			return false
		}
	}
	for _, n := range numbers {
		srv := s.server(atoi(n))
		m := v.member(srv.Number)
		switch {
		case m == nil:
			v.Servers = append(v.Servers, &vswitchServer{
				IPv4: srv.IPv4, IPv6Net: srv.IPv6Net, Number: srv.Number, Status: statusProcessing, reads: s.deliveryAfter,
			})
		case m.Status == statusFailed || m.leaving:
			m.Status, m.reads, m.leaving = statusProcessing, s.deliveryAfter, false
		}
	}
	w.WriteHeader(http.StatusCreated)
	return true
}

// removeVSwitchServers starts disconnecting members.
func (s *servers) removeVSwitchServers(w http.ResponseWriter, form url.Values, v *vswitch) bool {
	numbers := form["server[]"]
	for _, n := range numbers {
		if v.member(atoi(n)) == nil {
			api.WriteError(w, http.StatusNotFound, "SERVER_NOT_FOUND", "server \""+n+"\" not found")
			return false
		}
	}
	for _, n := range numbers {
		m := v.member(atoi(n))
		m.Status, m.reads, m.leaving = statusProcessing, s.deliveryAfter, true
	}
	w.WriteHeader(http.StatusCreated)
	return true
}

func (v *vswitch) member(number int) *vswitchServer {
	i := slices.IndexFunc(v.Servers, func(m *vswitchServer) bool { return m.Number == number })
	if i < 0 {
		return nil
	}
	return v.Servers[i]
}

// server returns the server with the given number, or nil.
func (s *servers) server(number int) *Server {
	i := slices.IndexFunc(s.list, func(x Server) bool { return x.Number == number })
	if i < 0 {
		return nil
	}
	return &s.list[i]
}

// atoi converts a number checked by the validator.
func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
