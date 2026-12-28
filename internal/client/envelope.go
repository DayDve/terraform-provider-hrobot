// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// Robot wraps most objects in an envelope named after their type: {"key": {...}} and
// [{"key": {...}}, ...]. An empty key means a bare object (vSwitch endpoints).

// get fetches one object.
func get[T any](ctx context.Context, c *Client, path, key string) (T, error) {
	return call[T](ctx, c, http.MethodGet, path, nil, key)
}

// list fetches a collection. Robot reports an empty collection as 404.
func list[T any](ctx context.Context, c *Client, path, key string) ([]T, error) {
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if IsNotFound(err) {
		return []T{}, nil
	}
	if err != nil {
		return nil, err
	}
	if key == "" {
		return unmarshal[[]T](data, http.MethodGet, path)
	}
	wrapped, err := unmarshal[[]map[string]T](data, http.MethodGet, path)
	if err != nil {
		return nil, err
	}
	items := make([]T, 0, len(wrapped))
	for _, w := range wrapped {
		item, err := unwrap(w, key, http.MethodGet, path)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// call sends a request and decodes the object in the response.
func call[T any](ctx context.Context, c *Client, method, path string, form url.Values, key string) (T, error) {
	var zero T
	data, err := c.do(ctx, method, path, form)
	if err != nil {
		return zero, err
	}
	if key == "" {
		return unmarshal[T](data, method, path)
	}
	wrapped, err := unmarshal[map[string]T](data, method, path)
	if err != nil {
		return zero, err
	}
	return unwrap(wrapped, key, method, path)
}

// exec sends a request whose response carries nothing of interest.
func exec(ctx context.Context, c *Client, method, path string, form url.Values) error {
	_, err := c.do(ctx, method, path, form)
	return err
}

func unwrap[T any](wrapped map[string]T, key, method, path string) (T, error) {
	item, ok := wrapped[key]
	if !ok {
		return item, fmt.Errorf("%s %s: response has no %q object", method, path, key)
	}
	return item, nil
}

func unmarshal[T any](data []byte, method, path string) (T, error) {
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return v, fmt.Errorf("%s %s: decoding response: %w", method, path, err)
	}
	return v, nil
}
