// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

const (
	requestTimeout = 60 * time.Second
	maxBodySize    = 10 << 20
)

// Form fields and values that several endpoints share.
const (
	formName             = "name"
	formCancellationDate = "cancellation_date"
	cancelNow            = "now" // a cancellation date
)

// Config holds what is needed to talk to the Robot API.
type Config struct {
	Endpoint string
	Username string
	Password string
	// Version of the provider, reported in the User-Agent header.
	Version string
	// PollInterval between reads of something Robot works on (an order, a boot job, a
	// firewall, servers joining a vSwitch) and between writes it refuses meanwhile; 30
	// seconds when zero.
	PollInterval time.Duration
}

// Client calls the Robot API. It is safe for concurrent use.
type Client struct {
	endpoint  string
	username  string
	password  string
	userAgent string
	http      *http.Client
	retry     retryPolicy
	gate      authGate

	serverCache  serverCache
	orderMu      sync.Mutex // see OrderServer
	pollInterval time.Duration
}

// New returns a client for the given configuration.
func New(cfg Config) *Client {
	return &Client{
		endpoint:     strings.TrimRight(cfg.Endpoint, "/"),
		username:     cfg.Username,
		password:     cfg.Password,
		userAgent:    "terraform-provider-hrobot/" + cfg.Version,
		http:         &http.Client{Timeout: requestTimeout},
		retry:        defaultRetryPolicy,
		pollInterval: cmp.Or(cfg.PollInterval, defaultPollInterval),
	}
}

// do sends a request through the auth gate and the retry loop and returns the
// body of a successful response. A nil form sends no body.
func (c *Client) do(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	probing, err := c.gate.enter(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	order := isOrderPath(path)
	if order && probing {
		// Robot answers 401 to orders while ordering is disabled, so an order
		// cannot settle the credentials: GET /key does instead.
		_, err := c.retrying(ctx, http.MethodGet, "/key", nil)
		c.gate.leave(true, err)
		if !provesCredentials(err) {
			return nil, fmt.Errorf("%s %s: not sent, checking the credentials: %w", method, path, err)
		}
	}
	data, err := c.retrying(ctx, method, path, form)
	if !order { // an order is sent only with proven credentials and tells nothing more
		c.gate.leave(probing, err)
	}
	return data, err
}

func isOrderPath(path string) bool {
	return strings.HasPrefix(path, "/order/")
}

// roundTrip sends one request and returns the body of a successful response.
func (c *Client) roundTrip(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, body)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	req.SetBasicAuth(c.username, c.password)
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, &transportError{err})
	}
	defer func() { _ = resp.Body.Close() }() // the body is fully read; a close error changes nothing

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize))
	tflog.Debug(ctx, "Robot API request", map[string]any{
		"method":      method,
		"path":        path,
		"status":      resp.StatusCode,
		"duration_ms": time.Since(start).Milliseconds(),
	})
	if err != nil {
		return nil, fmt.Errorf("%s %s: reading response: %w", method, path, &transportError{err})
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, parseError(method, path, resp.StatusCode, data)
	}
	return data, nil
}
