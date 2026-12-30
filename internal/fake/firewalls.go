// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

// Firewall is the firewall configuration of a server.
type Firewall struct {
	Status          string
	FilterIPv6      bool
	HetznerServices bool
	Input, Output   []FirewallRule

	pending int // requests left until a change is applied: in process until then
}

// FirewallRule is a firewall rule; an empty field is sent as null.
type FirewallRule struct {
	Name, IPVersion, SrcIP, DstIP, SrcPort, DstPort, Protocol, TCPFlags, Action string
}

// robotFirewall is what Robot sets up for a server: everything passes.
func robotFirewall() *Firewall {
	all := FirewallRule{Name: "Allow all", Action: "accept"}
	return &Firewall{Status: "active", HetznerServices: true, Input: []FirewallRule{all, all}, Output: []FirewallRule{all}}
}

// MarshalJSON sends empty fields as null, as Robot does.
func (r *FirewallRule) MarshalJSON() ([]byte, error) {
	null := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	return json.Marshal(map[string]*string{
		"name": null(r.Name), "ip_version": null(r.IPVersion), "src_ip": null(r.SrcIP), "dst_ip": null(r.DstIP),
		"src_port": null(r.SrcPort), "dst_port": null(r.DstPort), "protocol": null(r.Protocol),
		"tcp_flags": null(r.TCPFlags), "action": &r.Action,
	})
}

// firewall returns the firewall of a server, as Robot sets it up unless configured.
func (srv *Server) firewall() *Firewall {
	if srv.Firewall == nil {
		srv.Firewall = robotFirewall()
	}
	return srv.Firewall
}

func (s *servers) registerFirewalls(mux *http.ServeMux) {
	mux.HandleFunc("GET /firewall/{number}", s.serve(func(w http.ResponseWriter, srv *Server) {
		if fw := srv.firewall(); fw.pending > 0 {
			fw.pending--
		}
		writeFirewall(w, http.StatusOK, srv)
	}))
	mux.HandleFunc("POST /firewall/{number}", s.firewallWrite(http.StatusAccepted, func(r *http.Request, fw *Firewall) {
		fw.Status = r.PostFormValue("status")
		fw.FilterIPv6 = formTrue(r, "filter_ipv6")
		fw.HetznerServices = formTrue(r, "whitelist_hos")
		fw.Input = formRules(r, "input", fw.Input)
		fw.Output = formRules(r, "output", fw.Output)
	}))
	// What status Robot leaves is not documented: the fake keeps it, the worse case, as an
	// active firewall without rules discards everything.
	mux.HandleFunc("DELETE /firewall/{number}", s.firewallWrite(http.StatusOK, func(_ *http.Request, fw *Firewall) {
		*fw = Firewall{Status: fw.Status, HetznerServices: fw.HetznerServices}
	}))
}

// firewallWrite changes the firewall of the server of the request and answers with code. The
// firewall is in process until a later request; a write meanwhile is refused.
func (s *servers) firewallWrite(code int, change func(*http.Request, *Firewall)) http.HandlerFunc {
	return s.serveRequest(func(w http.ResponseWriter, r *http.Request, srv *Server) {
		fw := srv.firewall()
		if fw.pending > 0 {
			fw.pending--
			api.WriteError(w, http.StatusConflict, "FIREWALL_IN_PROCESS",
				"The firewall cannot be updated because a update is currently running")
			return
		}
		change(r, fw)
		fw.pending = s.deliveryAfter
		writeFirewall(w, code, srv)
	})
}

// formRules reads the rules of a direction from rules[direction][i][field]. Without any, it
// keeps the rules unless an empty rules[direction] clears them.
func formRules(r *http.Request, direction string, kept []FirewallRule) []FirewallRule {
	var rules []FirewallRule
	for i := 0; ; i++ {
		field := func(name string) string {
			return r.PostFormValue("rules[" + direction + "][" + strconv.Itoa(i) + "][" + name + "]")
		}
		action := field("action") // required, checked by the validator
		if action == "" {
			break
		}
		rules = append(rules, FirewallRule{
			Name: field("name"), IPVersion: field("ip_version"), SrcIP: field("src_ip"), DstIP: field("dst_ip"),
			SrcPort: field("src_port"), DstPort: field("dst_port"), Protocol: field("protocol"),
			TCPFlags: field("tcp_flags"), Action: action,
		})
	}
	if _, cleared := r.PostForm["rules["+direction+"]"]; rules == nil && !cleared {
		return kept
	}
	return rules
}

// writeFirewall answers with the firewall of a server; without rules, as the docs show a
// cleared one, with no lists.
func writeFirewall(w http.ResponseWriter, code int, srv *Server) {
	fw := srv.firewall()
	answer := &firewallAnswer{
		ServerIP: srv.IPv4, ServerNumber: srv.Number, Status: fw.Status, FilterIPv6: fw.FilterIPv6,
		HetznerServices: fw.HetznerServices, Port: "main", Rules: map[string][]FirewallRule{},
	}
	if fw.pending > 0 {
		answer.Status = statusInProcess
	}
	if len(fw.Input)+len(fw.Output) > 0 {
		answer.Rules["input"], answer.Rules["output"] = orEmpty(fw.Input), orEmpty(fw.Output)
	}
	api.WriteJSON(w, code, envelope("firewall", answer))
}

type firewallAnswer struct {
	ServerIP        *string                   `json:"server_ip"`
	ServerNumber    int                       `json:"server_number"`
	Status          string                    `json:"status"`
	FilterIPv6      bool                      `json:"filter_ipv6"`
	HetznerServices bool                      `json:"whitelist_hos"`
	Port            string                    `json:"port"`
	Rules           map[string][]FirewallRule `json:"rules"`
}
