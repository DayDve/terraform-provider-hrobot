// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestVSwitchRequests(t *testing.T) {
	const bare = `{"id":7,"name":"lan","vlan":4000,"cancelled":false}`
	const full = `{"id":7,"name":"lan","vlan":4000,"cancelled":false,` +
		`"server":[{"server_ip":null,"server_ipv6_net":"2001:db8::","server_number":321,"status":"ready"}],` +
		`"subnet":[{"ip":"192.0.2.0","mask":29,"gateway":"192.0.2.1"}],` +
		`"cloud_network":[{"id":3,"ip":"10.0.2.0","mask":24,"gateway":"10.0.2.1"}]}`
	want := VSwitch{
		ID: 7, Name: "lan", VLAN: 4000,
		Servers:       []VSwitchServer{{Number: 321, Status: VSwitchServerReady}},
		Subnets:       []VSwitchNetwork{{IP: "192.0.2.0", Mask: 29, Gateway: "192.0.2.1"}},
		CloudNetworks: []VSwitchNetwork{{ID: 3, IP: "10.0.2.0", Mask: 24, Gateway: "10.0.2.1"}},
	}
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
			call:   func(ctx context.Context, c *Client) (any, error) { return c.VSwitches(ctx) },
			method: http.MethodGet, path: "/vswitch", body: "[" + bare + "]",
			want: []VSwitch{{ID: 7, Name: "lan", VLAN: 4000}},
		},
		{
			name:   "list none",
			call:   func(ctx context.Context, c *Client) (any, error) { return c.VSwitches(ctx) },
			method: http.MethodGet, path: "/vswitch", body: "[]",
			want: []VSwitch{},
		},
		{
			name:   "get",
			call:   func(ctx context.Context, c *Client) (any, error) { return c.VSwitch(ctx, 7) },
			method: http.MethodGet, path: "/vswitch/7", body: full,
			want: want,
		},
		{
			name:   "create",
			call:   func(ctx context.Context, c *Client) (any, error) { return c.CreateVSwitch(ctx, "lan", 4000) },
			method: http.MethodPost, path: "/vswitch", form: "name=lan&vlan=4000", body: full,
			want: want,
		},
		{
			name: "update",
			call: func(ctx context.Context, c *Client) (any, error) {
				name, vlan := "lan", 4001
				return nil, c.UpdateVSwitch(ctx, 7, &name, &vlan)
			},
			method: http.MethodPost, path: "/vswitch/7", form: "name=lan&vlan=4001",
		},
		{
			name: "update vlan",
			call: func(ctx context.Context, c *Client) (any, error) {
				vlan := 4001
				return nil, c.UpdateVSwitch(ctx, 7, nil, &vlan)
			},
			method: http.MethodPost, path: "/vswitch/7", form: "vlan=4001",
		},
		{
			name: "add servers",
			call: func(ctx context.Context, c *Client) (any, error) {
				return nil, c.AddVSwitchServers(ctx, 7, []int{1, 2})
			},
			method: http.MethodPost, path: "/vswitch/7/server", form: "server%5B%5D=1&server%5B%5D=2",
		},
		{
			name: "remove servers",
			call: func(ctx context.Context, c *Client) (any, error) {
				return nil, c.RemoveVSwitchServers(ctx, 7, []int{1})
			},
			method: http.MethodDelete, path: "/vswitch/7/server", form: "server%5B%5D=1",
		},
		{
			name:   "cancel",
			call:   func(ctx context.Context, c *Client) (any, error) { return nil, c.CancelVSwitch(ctx, 7) },
			method: http.MethodDelete, path: "/vswitch/7", form: "cancellation_date=now",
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

const vswitchInProcess = `{"error":{"status":409,"code":"VSWITCH_IN_PROCESS","message":"There is a update running"}}`

func TestVSwitchWriteWaitsForTheLock(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, vswitchInProcess)
			return
		}
		w.WriteHeader(http.StatusCreated)
	})
	c.pollInterval = time.Millisecond
	name := "lan"
	if err := c.UpdateVSwitch(t.Context(), 7, &name, nil); err != nil || calls.Load() != 3 {
		t.Errorf("UpdateVSwitch() = %v after %d calls, want success after 3", err, calls.Load())
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	c = newTestClient(t, respond(http.StatusConflict, vswitchInProcess))
	c.pollInterval = time.Millisecond
	if err := c.CancelVSwitch(ctx, 7); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("CancelVSwitch() while locked = %v, want the timeout", err)
	}
}

func TestWaitVSwitch(t *testing.T) {
	var reads atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		status := "processing"
		if reads.Add(1) == 3 {
			status = "failed"
		}
		_, _ = io.WriteString(w, `{"id":7,"name":"lan","vlan":4000,"cancelled":false,"subnet":[],"cloud_network":[],`+
			`"server":[{"server_ip":null,"server_ipv6_net":"2001:db8::","server_number":1,"status":"`+status+`"}]}`)
	})
	c.pollInterval = time.Millisecond
	v, err := c.WaitVSwitch(t.Context(), 7)
	if err != nil || reads.Load() != 3 || v.Servers[0].Status != VSwitchServerFailed {
		t.Errorf("WaitVSwitch() = %+v, %v after %d reads; want failed after 3", v, err, reads.Load())
	}
}
