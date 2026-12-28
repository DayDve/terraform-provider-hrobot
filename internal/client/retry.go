// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// retryPolicy is an exponential backoff bounded by a total waiting budget.
type retryPolicy struct {
	baseDelay time.Duration
	maxDelay  time.Duration
	maxWait   time.Duration
}

// The API reports a limit and its window, but not when the window frees up,
// so waiting longer than a couple of minutes rarely pays off.
var defaultRetryPolicy = retryPolicy{
	baseDelay: 5 * time.Second,
	maxDelay:  time.Minute,
	maxWait:   2 * time.Minute,
}

func (p retryPolicy) delay(attempt int) time.Duration {
	if attempt >= 16 { // avoid overflowing the shift; the budget ends long before
		return p.maxDelay
	}
	return min(p.baseDelay<<attempt, p.maxDelay)
}

// retrying sends a request, repeating it while the failure is retryable and the budget lasts.
func (c *Client) retrying(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	var waited time.Duration
	for attempt := 0; ; attempt++ {
		data, err := c.roundTrip(ctx, method, path, form)
		if err == nil || !retryable(method, err) || ctx.Err() != nil {
			return data, err
		}
		delay := min(c.retry.delay(attempt), c.retry.maxWait-waited)
		if delay <= 0 {
			return nil, fmt.Errorf("gave up after retrying for %s: %w", waited, err)
		}
		tflog.Debug(ctx, "Retrying Robot API request", map[string]any{
			"method": method,
			"path":   path,
			"delay":  delay.String(),
			"error":  err.Error(),
		})
		if err := sleep(ctx, delay); err != nil {
			return nil, fmt.Errorf("%s %s: waiting to retry: %w", method, path, err)
		}
		waited += delay
	}
}

// retryable reports whether repeating the request is safe and may help.
// Rate limited and maintenance responses mean the request was not processed;
// after a transport error only a GET is safe to repeat: a POST may have been
// processed, and repeating an order would buy a second server.
func retryable(method string, err error) bool {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusServiceUnavailable || apiErr.isRateLimit()
	}
	var tErr *transportError
	return errors.As(err, &tErr) && method == http.MethodGet
}

// defaultPollInterval spaces the reads of something Robot works on, and the writes Robot
// refuses while it does: its rate limits are low.
const defaultPollInterval = 30 * time.Second

// poll reads something at the poll interval until done reports it settled. what names it
// in the error of a timeout.
func poll[T any](ctx context.Context, c *Client, what string, read func() (T, error), done func(*T) bool) (T, error) {
	for {
		v, err := read()
		if err != nil || done(&v) {
			return v, err
		}
		if err := sleep(ctx, c.pollInterval); err != nil {
			return v, fmt.Errorf("waiting for %s: %w", what, err)
		}
	}
}

// writeLocked sends a write, repeated at the poll interval while Robot refuses it with
// lockCode: it locks some objects for a while after a change.
func (c *Client) writeLocked(ctx context.Context, lockCode, method, path string, form url.Values) error {
	for {
		err := exec(ctx, c, method, path, form)
		if !hasCode(err, lockCode) {
			return err
		}
		if waitErr := sleep(ctx, c.pollInterval); waitErr != nil {
			return fmt.Errorf("%w; gave up waiting: %w", err, waitErr)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
