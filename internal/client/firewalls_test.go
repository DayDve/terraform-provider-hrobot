// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"testing"
)

func TestFirewallRequests(t *testing.T) {
	const fw = `{"firewall":{"server_ip":"192.0.2.1","server_number":1,"status":"active","filter_ipv6":false,` +
		`"whitelist_hos":true,"port":"main","rules":{"input":[{"ip_version":"ipv4","name":"ssh","dst_ip":null,` +
		`"src_ip":"203.0.113.0/24","dst_port":"22","src_port":null,"protocol":"tcp","tcp_flags":null,"action":"accept"}],` +
		`"output":[]}}}`
	want := Firewall{Status: FirewallActive, HetznerServices: true, Rules: FirewallRules{
		Input: []FirewallRule{{
			Name: "ssh", IPVersion: "ipv4", SrcIP: "203.0.113.0/24", DstPort: "22", Protocol: "tcp", Action: "accept",
		}},
		Output: []FirewallRule{},
	}}
	tests := []struct {
		name   string
		call   func(context.Context, *Client) (any, error)
		method string
		form   url.Values
		body   string
		want   any
	}{
		{
			name:   "get",
			call:   func(ctx context.Context, c *Client) (any, error) { return c.Firewall(ctx, 1) },
			method: http.MethodGet, body: fw, want: want,
		},
		{
			name:   "get cleared",
			call:   func(ctx context.Context, c *Client) (any, error) { return c.Firewall(ctx, 1) },
			method: http.MethodGet,
			body: `{"firewall":{"server_ip":"192.0.2.1","server_number":1,"status":"in process","filter_ipv6":false,` +
				`"whitelist_hos":true,"port":"main","rules":{}}}`,
			want: Firewall{Status: FirewallInProcess, HetznerServices: true},
		},
		{
			name:   "set",
			call:   func(ctx context.Context, c *Client) (any, error) { return nil, c.SetFirewall(ctx, 1, &want) },
			method: http.MethodPost, body: fw,
			form: url.Values{
				"status": {"active"}, "filter_ipv6": {"false"}, "whitelist_hos": {"true"},
				"rules[input][0][name]": {"ssh"}, "rules[input][0][ip_version]": {"ipv4"},
				"rules[input][0][src_ip]": {"203.0.113.0/24"}, "rules[input][0][dst_port]": {"22"},
				"rules[input][0][protocol]": {"tcp"}, "rules[input][0][action]": {"accept"}, "rules[output]": {""},
			},
		},
		{
			name:   "clear",
			call:   func(ctx context.Context, c *Client) (any, error) { return nil, c.ClearFirewall(ctx, 1) },
			method: http.MethodDelete, body: fw, form: url.Values{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				form, _ := url.ParseQuery(string(body))
				if r.Method != tt.method || r.URL.Path != "/firewall/1" || (tt.form != nil && !reflect.DeepEqual(form, tt.form)) {
					t.Errorf("request = %s %s %v, want %s /firewall/1 %v", r.Method, r.URL.Path, form, tt.method, tt.form)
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
