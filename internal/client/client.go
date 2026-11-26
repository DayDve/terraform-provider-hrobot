package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

const (
	requestTimeout = 60 * time.Second
	maxBodySize    = 10 << 20
)

// Config holds what is needed to talk to the Robot API.
type Config struct {
	Endpoint string
	Username string
	Password string
	// Version of the provider, reported in the User-Agent header.
	Version string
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

	serverCache serverCache
}

// New returns a client for the given configuration.
func New(cfg Config) *Client {
	return &Client{
		endpoint:  strings.TrimRight(cfg.Endpoint, "/"),
		username:  cfg.Username,
		password:  cfg.Password,
		userAgent: "terraform-provider-hrobot/" + cfg.Version,
		http:      &http.Client{Timeout: requestTimeout},
		retry:     defaultRetryPolicy,
	}
}

// do sends a request through the auth gate and the retry loop and returns the
// body of a successful response. A nil form sends no body.
func (c *Client) do(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	order := isOrderPath(path)
	if order {
		if err := c.proveCredentials(ctx); err != nil {
			return nil, fmt.Errorf("%s %s: not sent: %w", method, path, err)
		}
	}
	probing, err := c.gate.enter(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	data, err := c.retrying(ctx, method, path, form)
	outcome := err
	if order && hasStatus(err, http.StatusUnauthorized) {
		outcome = nil // the credentials are proven: ordering is disabled
	}
	c.gate.leave(probing, outcome)
	return data, err
}

// proveCredentials makes sure the auth gate has seen the credentials accepted. Robot answers
// 401 to orders when ordering is disabled, so an order request cannot prove them itself.
func (c *Client) proveCredentials(ctx context.Context) error {
	probing, err := c.gate.enter(ctx)
	if err != nil || !probing { // rejected earlier, or already proven
		return err
	}
	_, err = c.retrying(ctx, http.MethodGet, "/key", nil)
	c.gate.leave(true, err)
	if err != nil && (!IsAPIError(err) || hasStatus(err, http.StatusUnauthorized)) {
		return err
	}
	return nil // any other answer, e.g. 404 for no keys, proves the credentials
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
