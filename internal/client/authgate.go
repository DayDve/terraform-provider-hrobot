// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
)

// authGate keeps a wrong password from costing more than one failed login per run:
// Robot blocks the client IP for 10 minutes after 3 failed logins, while Terraform
// runs operations in parallel. Until a response proves the credentials, requests go
// one at a time; after a 401 every request fails without reaching the API.
type authGate struct {
	mu       sync.Mutex
	verified bool
	rejected error
	probe    chan struct{} // closed when the request in flight settles the credentials
}

// enter waits until a request may be sent. A probing caller must report the
// outcome with leave.
func (g *authGate) enter(ctx context.Context) (probing bool, err error) {
	for {
		g.mu.Lock()
		switch {
		case g.rejected != nil:
			g.mu.Unlock()
			return false, fmt.Errorf("not sent, credentials were rejected earlier: %w", g.rejected)
		case g.verified:
			g.mu.Unlock()
			return false, nil
		case g.probe == nil:
			g.probe = make(chan struct{})
			g.mu.Unlock()
			return true, nil
		}
		wait := g.probe
		g.mu.Unlock()

		select {
		case <-wait:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

// leave records what the outcome of a request tells about the credentials.
func (g *authGate) leave(probing bool, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	switch {
	case hasStatus(err, http.StatusUnauthorized):
		g.rejected = err
	case provesCredentials(err):
		g.verified = true
	}
	if probing {
		close(g.probe)
		g.probe = nil
	}
}

// provesCredentials reports whether the outcome of a request shows the credentials accepted:
// a success or a client error other than 401 and 403. A 403 rate limit and a 5xx, such as
// a maintenance page, may come from in front of the authentication.
func provesCredentials(err error) bool {
	var apiErr *Error
	if err == nil {
		return true
	}
	return errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500 &&
		apiErr.Status != http.StatusUnauthorized && apiErr.Status != http.StatusForbidden
}
