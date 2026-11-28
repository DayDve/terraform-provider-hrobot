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
	for {
		armed, err := c.BootArmed(ctx, number, job)
		if err != nil || !armed {
			return err
		}
		if err := sleep(ctx, c.pollInterval); err != nil {
			return fmt.Errorf("waiting for server %d to boot the %s job: %w", number, job, err)
		}
	}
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
