// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"net/http"
	"slices"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

type ipCancellation struct {
	IP               string  `json:"ip"`
	ServerNumber     int     `json:"server_number"`
	EarliestDate     string  `json:"earliest_cancellation_date"`
	Cancelled        bool    `json:"cancelled"`
	CancellationDate *string `json:"cancellation_date"`
}

// cancelIP cancels the main IPv4 address of a server at once. The fake knows no other
// addresses and no cancellations at a later date.
func (s *servers) cancelIP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ip := r.PathValue("ip")
	i := slices.IndexFunc(s.list, func(x Server) bool { return x.IPv4 != nil && *x.IPv4 == ip })
	if i < 0 {
		api.WriteError(w, http.StatusNotFound, "IP_NOT_FOUND", "IP address not found")
		return
	}
	if r.PostFormValue("cancellation_date") != cancelNow {
		writeInvalid(w, "cancellation_date")
		return
	}
	srv := &s.list[i]
	srv.IPv4 = nil
	if srv.IPs = slices.DeleteFunc(srv.IPs, func(x string) bool { return x == ip }); len(srv.IPs) == 0 {
		srv.IPs = nil // Robot sends null for none
	}
	today := earliestCancellation()
	api.WriteJSON(w, http.StatusOK, envelope("cancellation", &ipCancellation{
		IP: ip, ServerNumber: srv.Number, EarliestDate: today, Cancelled: true, CancellationDate: &today,
	}))
}
