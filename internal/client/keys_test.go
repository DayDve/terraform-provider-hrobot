// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"testing"
)

func TestSSHKeyRequests(t *testing.T) {
	const fp = "00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"
	const key = `{"key":{"name":"me","fingerprint":"` + fp + `","data":"ssh-ed25519 AAAA"}}`
	want := SSHKey{Name: "me", Fingerprint: fp, Data: "ssh-ed25519 AAAA"}

	tests := []struct {
		name   string
		call   func(context.Context, *Client) (any, error)
		method string
		path   string
		form   string
		body   string
		want   any
	}{
		{
			name:   "list",
			call:   func(ctx context.Context, c *Client) (any, error) { return c.SSHKeys(ctx) },
			method: http.MethodGet, path: "/key", body: "[" + key + "]",
			want: []SSHKey{want},
		},
		{
			name:   "get",
			call:   func(ctx context.Context, c *Client) (any, error) { return c.SSHKey(ctx, fp) },
			method: http.MethodGet, path: "/key/" + fp, body: key,
			want: want,
		},
		{
			name: "create",
			call: func(ctx context.Context, c *Client) (any, error) {
				return c.CreateSSHKey(ctx, "me", "ssh-ed25519 AAAA")
			},
			method: http.MethodPost, path: "/key", form: "data=ssh-ed25519+AAAA&name=me", body: key,
			want: want,
		},
		{
			name:   "rename",
			call:   func(ctx context.Context, c *Client) (any, error) { return c.RenameSSHKey(ctx, fp, "me") },
			method: http.MethodPost, path: "/key/" + fp, form: "name=me", body: key,
			want: want,
		},
		{
			name:   "delete",
			call:   func(ctx context.Context, c *Client) (any, error) { return nil, c.DeleteSSHKey(ctx, fp) },
			method: http.MethodDelete, path: "/key/" + fp,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				form, _ := io.ReadAll(r.Body)
				if r.Method != tt.method || r.URL.Path != tt.path || string(form) != tt.form {
					t.Errorf("request = %s %s %q, want %s %s %q", r.Method, r.URL.Path, form, tt.method, tt.path, tt.form)
				}
				_, _ = io.WriteString(w, tt.body)
			})
			got, err := tt.call(t.Context(), c)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
