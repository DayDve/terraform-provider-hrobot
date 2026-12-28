// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"testing"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

func TestVSwitches(t *testing.T) {
	ctx := t.Context()
	c := newClient(t)
	if all, err := c.VSwitches(ctx); err != nil || len(all) != 0 {
		t.Fatalf("VSwitches() = %v, %v; want none", all, err)
	}
	v, err := c.CreateVSwitch(ctx, "lan", 4000)
	if err != nil || v.ID == 0 || v.Name != "lan" || v.VLAN != 4000 || v.Servers == nil {
		t.Fatalf("CreateVSwitch() = %+v, %v", v, err)
	}
	// Each change locks the vSwitch for the next one, which the client waits out.
	name, vlan := "renamed", 4002
	if err := c.UpdateVSwitch(ctx, v.ID, &name, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateVSwitch(ctx, v.ID, nil, &vlan); err != nil {
		t.Fatal(err)
	}
	all, err := c.VSwitches(ctx)
	if want := (client.VSwitch{ID: v.ID, Name: "renamed", VLAN: 4002}); err != nil || len(all) != 1 || all[0].Name != want.Name ||
		all[0].VLAN != want.VLAN || all[0].Servers != nil {
		t.Errorf("VSwitches() = %+v, %v; want %+v without servers", all, err, want)
	}
	if err := c.CancelVSwitch(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.CancelVSwitch(ctx, v.ID); !client.IsNotFound(err) {
		t.Errorf("CancelVSwitch() once cancelled: %v, want 404", err)
	}
	if _, err := c.VSwitch(ctx, v.ID); !client.IsNotFound(err) {
		t.Errorf("VSwitch() once cancelled: %v, want 404", err)
	}
}

func TestVSwitchServers(t *testing.T) {
	ctx := t.Context()
	c := newClient(t, WithServers(Server{Number: 1, IPv6Net: "2001:db8:1::"}, Server{Number: 2, IPv6Net: "2001:db8:2::", VSwitchFails: true}))
	v, err := c.CreateVSwitch(ctx, "lan", 4000)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddVSwitchServers(ctx, v.ID, []int{1, 3}); !hasStatus(err, 404) {
		t.Errorf("AddVSwitchServers(unknown server) = %v, want 404", err)
	}
	if err := c.AddVSwitchServers(ctx, v.ID, []int{1, 2}); err != nil {
		t.Fatal(err)
	}
	if v, err = c.VSwitch(ctx, v.ID); err != nil || len(v.Servers) != 2 || v.Servers[0].Status != client.VSwitchServerProcessing {
		t.Fatalf("VSwitch() right after adding = %+v, %v; want 2 processing", v, err)
	}
	v, err = c.WaitVSwitch(ctx, v.ID)
	want := []client.VSwitchServer{{Number: 1, Status: client.VSwitchServerReady}, {Number: 2, Status: client.VSwitchServerFailed}}
	if err != nil || len(v.Servers) != 2 || v.Servers[0] != want[0] || v.Servers[1] != want[1] {
		t.Fatalf("WaitVSwitch() = %+v, %v; want %+v", v.Servers, err, want)
	}
	if err := c.AddVSwitchServers(ctx, v.ID, []int{2}); err != nil { // tried again
		t.Fatal(err)
	}
	if v, err = c.VSwitch(ctx, v.ID); err != nil || v.Servers[1].Status != client.VSwitchServerProcessing {
		t.Fatalf("VSwitch() after adding a failed server again = %+v, %v; want it processing", v.Servers, err)
	}
	if err := c.RemoveVSwitchServers(ctx, v.ID, []int{2}); err != nil {
		t.Fatal(err)
	}
	if v, err = c.WaitVSwitch(ctx, v.ID); err != nil || len(v.Servers) != 1 || v.Servers[0] != want[0] {
		t.Fatalf("WaitVSwitch() after removing = %+v, %v; want %+v", v.Servers, err, want[:1])
	}
	if err := c.RemoveVSwitchServers(ctx, v.ID, []int{2}); !hasStatus(err, 404) {
		t.Errorf("RemoveVSwitchServers(not a member) = %v, want 404", err)
	}
}

func TestVSwitchDropsCancelledServers(t *testing.T) {
	ctx := t.Context()
	c := newClient(t, WithServers(Server{Number: 1, IPv6Net: "2001:db8:1::"}))
	v, err := c.CreateVSwitch(ctx, "lan", 4000)
	if err == nil {
		err = c.AddVSwitchServers(ctx, v.ID, []int{1})
	}
	if err == nil {
		err = c.CancelServer(ctx, 1, "now", false)
	}
	if err != nil {
		t.Fatal(err)
	}
	if v, err = c.VSwitch(ctx, v.ID); err != nil || len(v.Servers) != 0 {
		t.Errorf("VSwitch() once its server is cancelled = %+v, %v; want no servers", v.Servers, err)
	}
}
