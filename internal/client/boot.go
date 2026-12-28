// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// Boot jobs Robot runs on the next boot of a server.
const (
	BootLinux  = "linux"  // installs an image
	BootRescue = "rescue" // starts the rescue system
)

// ResetHardware is the reset button of the web interface.
const ResetHardware = "hw"

// lang is the only language Robot offers for its images.
const lang = "en"

type bootJob struct {
	Active bool `json:"active"`
}

// BootArmed reports whether a boot job is armed for the next boot of a server.
func (c *Client) BootArmed(ctx context.Context, number int, job string) (bool, error) {
	b, err := get[bootJob](ctx, c, bootPath(number, job), job)
	return b.Active, err
}

// ArmLinux arms the installation of an image, with keys for root, for the next boot.
func (c *Client) ArmLinux(ctx context.Context, number int, dist string, keys []string) error {
	form := url.Values{"dist": {dist}, "lang": {lang}, "authorized_key[]": keys}
	return exec(ctx, c, http.MethodPost, bootPath(number, BootLinux), form)
}

// ArmRescue arms the Linux rescue system, with keys for root, for the next boot.
func (c *Client) ArmRescue(ctx context.Context, number int, keys []string) error {
	form := url.Values{"os": {"linux"}, "authorized_key[]": keys}
	return exec(ctx, c, http.MethodPost, bootPath(number, BootRescue), form)
}

// DisarmBoot disarms a boot job.
func (c *Client) DisarmBoot(ctx context.Context, number int, job string) error {
	return exec(ctx, c, http.MethodDelete, bootPath(number, job), nil)
}

// WaitBootTaken polls a boot job until the server has booted it. The installation of an
// image goes on after that by itself.
func (c *Client) WaitBootTaken(ctx context.Context, number int, job string) error {
	_, err := poll(ctx, c, fmt.Sprintf("server %d to boot the %s job", number, job),
		func() (bool, error) { return c.BootArmed(ctx, number, job) },
		func(armed *bool) bool { return !*armed })
	return err
}

// ResetTypes lists the reset types a server offers, e.g. sw, hw and man.
func (c *Client) ResetTypes(ctx context.Context, number int) ([]string, error) {
	r, err := get[struct {
		Type []string `json:"type"`
	}](ctx, c, resetPath(number), "reset")
	return r.Type, err
}

// Reset resets a server; Robot allows 50 resets per hour.
func (c *Client) Reset(ctx context.Context, number int, typ string) error {
	defer c.serverCache.drop() // the status changes, e.g. while an image is installed
	return exec(ctx, c, http.MethodPost, resetPath(number), url.Values{"type": {typ}})
}

func bootPath(number int, job string) string {
	return fmt.Sprintf("/boot/%d/%s", number, job)
}

func resetPath(number int) string {
	return fmt.Sprintf("/reset/%d", number)
}

// Installation is the last installation of an image Robot did on a server.
type Installation struct {
	Dist string
	// Active is true while the installation is armed and not yet taken by the server.
	Active bool
	// HostKeys maps key types (RSA, ECDSA, ED25519) to SHA256 fingerprints in base64.
	HostKeys map[string]string
}

// LastInstallation returns the last installation of an image Robot did on a server, nil if
// Robot knows of none: an image installed with the order or by installimage leaves no record.
func (c *Client) LastInstallation(ctx context.Context, number int) (*Installation, error) {
	last, err := get[struct {
		Dist    string `json:"dist"`
		Active  bool   `json:"active"`
		HostKey []struct {
			Key struct {
				Type        string `json:"type"`
				Fingerprint string `json:"fingerprint"`
			} `json:"key"`
		} `json:"host_key"`
	}](ctx, c, bootPath(number, BootLinux)+"/last", BootLinux)
	if IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	keys := make(map[string]string, len(last.HostKey))
	for _, k := range last.HostKey {
		keys[k.Key.Type] = k.Key.Fingerprint
	}
	return &Installation{Dist: last.Dist, Active: last.Active, HostKeys: keys}, nil
}
