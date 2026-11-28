package fake

import (
	"net/http"
	"slices"

	"github.com/DayDve/terraform-provider-hrobot/api"
)

// rescueOS is the only rescue system the fake offers.
const rescueOS = "linux"

type linuxBoot struct {
	ServerNumber  int     `json:"server_number"`
	Dist          any     `json:"dist"` // the armed image, or the images offered
	Lang          any     `json:"lang"`
	Active        bool    `json:"active"`
	Password      *string `json:"password"` // always null: the fake hands out no passwords
	AuthorizedKey []any   `json:"authorized_key"`
	HostKey       []any   `json:"host_key"`
}

type rescueBoot struct {
	ServerNumber  int     `json:"server_number"`
	OS            any     `json:"os"` // the armed system, or the systems offered
	Active        bool    `json:"active"`
	Password      *string `json:"password"`
	AuthorizedKey []any   `json:"authorized_key"`
	HostKey       []any   `json:"host_key"`
}

// serve answers with the server of the request, after any change.
func (s *servers) serve(answer func(http.ResponseWriter, *Server)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if srv := s.find(w, r); srv != nil {
			answer(w, srv)
		}
	}
}

// booted answers with a boot job after counting the read: a reset server takes its jobs
// on the configured read.
func booted(write func(http.ResponseWriter, *Server)) func(http.ResponseWriter, *Server) {
	return func(w http.ResponseWriter, srv *Server) {
		if srv.booting > 0 {
			srv.booting--
			if srv.booting == 0 {
				srv.linux, srv.rescue = nil, false
			}
		}
		write(w, srv)
	}
}

func writeLinux(w http.ResponseWriter, srv *Server) {
	b := &linuxBoot{ServerNumber: srv.Number, Dist: []string{}, Lang: []string{"en"}, AuthorizedKey: []any{}, HostKey: []any{}}
	if srv.linux != nil {
		b.Dist, b.Lang, b.Active = *srv.linux, "en", true
	}
	api.WriteJSON(w, http.StatusOK, envelope("linux", b))
}

func writeRescue(w http.ResponseWriter, srv *Server) {
	b := &rescueBoot{ServerNumber: srv.Number, OS: []string{rescueOS}, AuthorizedKey: []any{}, HostKey: []any{}}
	if srv.rescue {
		b.OS, b.Active = rescueOS, true
	}
	api.WriteJSON(w, http.StatusOK, envelope("rescue", b))
}

// armLinux arms an image of the catalog for the next boot.
func (s *servers) armLinux(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv := s.find(w, r)
	dist := r.PostFormValue("dist")
	switch {
	case srv == nil:
		return
	case !slices.ContainsFunc(s.products, func(p Product) bool { return slices.Contains(p.Dists, dist) }):
		writeInvalid(w, "dist")
		return
	case !s.keys.haveAll(r.PostForm["authorized_key[]"]):
		writeInvalid(w, "authorized_key")
		return
	}
	srv.linux = &dist
	writeLinux(w, srv)
}

// armRescue arms the Linux rescue system for the next boot.
func (s *servers) armRescue(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv := s.find(w, r)
	switch {
	case srv == nil:
		return
	case r.PostFormValue("os") != rescueOS:
		writeInvalid(w, "os")
		return
	case !s.keys.haveAll(r.PostForm["authorized_key[]"]):
		writeInvalid(w, "authorized_key")
		return
	}
	srv.rescue = true
	writeRescue(w, srv)
}

func resetTypes(srv *Server) []string {
	if srv.ResetTypes == nil {
		return []string{"sw", "hw", "man"}
	}
	return srv.ResetTypes
}

func writeResetTypes(w http.ResponseWriter, srv *Server) {
	api.WriteJSON(w, http.StatusOK, map[string]any{"reset": map[string]any{
		"server_number": srv.Number, "type": resetTypes(srv), "operating_status": "not supported",
	}})
}

// reset reboots a server, which takes the armed jobs on a later read of them.
func (s *servers) reset(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srv := s.find(w, r)
	typ := r.PostFormValue("type")
	switch {
	case srv == nil:
		return
	case !slices.Contains(resetTypes(srv), typ):
		writeInvalid(w, "type")
		return
	}
	srv.booting = s.deliveryAfter
	api.WriteJSON(w, http.StatusOK, map[string]any{"reset": map[string]any{"server_number": srv.Number, "type": typ}})
}
