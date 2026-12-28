// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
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

type hostKey struct {
	Key struct {
		Fingerprint string `json:"fingerprint"`
		Type        string `json:"type"`
		Size        int    `json:"size"`
	} `json:"key"`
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
	return s.serveRequest(func(w http.ResponseWriter, _ *http.Request, srv *Server) { answer(w, srv) })
}

// serveRequest is serve for an answer that needs the request.
func (s *servers) serveRequest(answer func(http.ResponseWriter, *http.Request, *Server)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if srv := s.find(w, r); srv != nil {
			answer(w, r, srv)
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
				install(srv)
			}
		}
		write(w, srv)
	}
}

// install takes the boot jobs of a server: an armed image is installed.
func install(srv *Server) {
	if srv.linux != nil {
		srv.installs++
		srv.installed = srv.linux
	}
	srv.linux, srv.rescue = nil, false
}

// writeLastLinux answers with the installation armed, or else the last image Robot installed,
// whose host keys change with every installation.
func writeLastLinux(w http.ResponseWriter, srv *Server) {
	last := &linuxBoot{ServerNumber: srv.Number, Lang: "en", AuthorizedKey: []any{}, HostKey: []any{}}
	switch {
	case srv.linux != nil:
		last.Dist, last.Active = *srv.linux, true
	case srv.installed != nil:
		last.Dist = *srv.installed
		for _, typ := range []string{"RSA", "ECDSA", "ED25519"} {
			var k hostKey
			sum := sha256.Sum256(fmt.Appendf(nil, "%d/%d/%s", srv.Number, srv.installs, typ))
			k.Key.Fingerprint, k.Key.Type, k.Key.Size = base64.RawStdEncoding.EncodeToString(sum[:]), typ, 256
			last.HostKey = append(last.HostKey, k)
		}
	default:
		api.WriteError(w, http.StatusNotFound, "NOT_FOUND", "No installation found")
		return
	}
	api.WriteJSON(w, http.StatusOK, envelope("linux", last))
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
