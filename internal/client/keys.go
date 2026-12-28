// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"net/http"
	"net/url"
)

// SSHKey is a public key stored in Robot.
type SSHKey struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	// Data is the public key in OpenSSH format.
	Data string `json:"data"`
}

// SSHKeys lists all keys.
func (c *Client) SSHKeys(ctx context.Context) ([]SSHKey, error) {
	return list[SSHKey](ctx, c, "/key", "key")
}

// SSHKey returns the key with the given fingerprint.
func (c *Client) SSHKey(ctx context.Context, fingerprint string) (SSHKey, error) {
	return get[SSHKey](ctx, c, keyPath(fingerprint), "key")
}

// CreateSSHKey stores a public key under the given name.
func (c *Client) CreateSSHKey(ctx context.Context, name, data string) (SSHKey, error) {
	return call[SSHKey](ctx, c, http.MethodPost, "/key", url.Values{formName: {name}, "data": {data}}, "key")
}

// RenameSSHKey changes the name of a key.
func (c *Client) RenameSSHKey(ctx context.Context, fingerprint, name string) (SSHKey, error) {
	return call[SSHKey](ctx, c, http.MethodPost, keyPath(fingerprint), url.Values{formName: {name}}, "key")
}

// DeleteSSHKey deletes a key.
func (c *Client) DeleteSSHKey(ctx context.Context, fingerprint string) error {
	return exec(ctx, c, http.MethodDelete, keyPath(fingerprint), nil)
}

func keyPath(fingerprint string) string {
	return "/key/" + url.PathEscape(fingerprint)
}
