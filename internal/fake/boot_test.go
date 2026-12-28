// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package fake

import (
	"maps"
	"slices"
	"testing"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

func TestBootJobs(t *testing.T) {
	c := newClient(t, ax42, WithServers(Server{Number: 1}))
	ctx := t.Context()
	keys := storeKey(t, c)

	if err := c.ArmLinux(ctx, 1, "Windows", keys); !client.IsAPIError(err) {
		t.Errorf("ArmLinux() of an unknown image = %v, want INVALID_INPUT", err)
	}
	if err := c.ArmLinux(ctx, 1, "Debian 13 base", []string{"00:11"}); !client.IsAPIError(err) {
		t.Errorf("ArmLinux() with an unknown key = %v, want INVALID_INPUT", err)
	}
	for _, arm := range []func() error{
		func() error { return c.ArmLinux(ctx, 1, "Debian 13 base", keys) },
		func() error { return c.ArmRescue(ctx, 1, keys) },
	} {
		if err := arm(); err != nil {
			t.Fatal(err)
		}
	}
	for _, job := range []string{client.BootLinux, client.BootRescue} {
		if armed, err := c.BootArmed(ctx, 1, job); err != nil || !armed {
			t.Errorf("BootArmed(%s) = %v, %v; want armed", job, armed, err)
		}
	}
	if err := c.DisarmBoot(ctx, 1, client.BootRescue); err != nil {
		t.Fatal(err)
	}
	if armed, err := c.BootArmed(ctx, 1, client.BootRescue); err != nil || armed {
		t.Errorf("BootArmed(rescue) after disarming = %v, %v", armed, err)
	}
}

func TestResetsTakeTheBootJobs(t *testing.T) {
	c := newClient(t, ax42, WithServers(Server{Number: 1}, Server{Number: 2, ResetTypes: []string{"man"}}))
	ctx := t.Context()
	keys := storeKey(t, c)
	if err := c.ArmLinux(ctx, 1, "Debian 13 base", keys); err != nil {
		t.Fatal(err)
	}
	if types, err := c.ResetTypes(ctx, 2); err != nil || !slices.Equal(types, []string{"man"}) {
		t.Errorf("ResetTypes(2) = %v, %v", types, err)
	}
	if err := c.Reset(ctx, 2, client.ResetHardware); !client.IsAPIError(err) {
		t.Errorf("Reset() of a type not offered = %v, want INVALID_INPUT", err)
	}
	if i, err := c.LastInstallation(ctx, 1); err != nil || i == nil || !i.Active || len(i.HostKeys) != 0 {
		t.Errorf("LastInstallation() before the reset = %+v, %v; want the armed one", i, err)
	}
	if err := c.Reset(ctx, 1, client.ResetHardware); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitBootTaken(ctx, 1, client.BootLinux); err != nil {
		t.Errorf("WaitBootTaken() after the reset = %v", err)
	}
	first, err := c.LastInstallation(ctx, 1)
	if err != nil || first == nil || first.Dist != "Debian 13 base" || len(first.HostKeys) != 3 {
		t.Fatalf("LastInstallation() = %+v, %v", first, err)
	}

	if err := c.ArmLinux(ctx, 1, "Debian 13 base", keys); err != nil {
		t.Fatal(err)
	}
	if err := c.Reset(ctx, 1, client.ResetHardware); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitBootTaken(ctx, 1, client.BootLinux); err != nil {
		t.Fatal(err)
	}
	if again, err := c.LastInstallation(ctx, 1); err != nil || maps.Equal(again.HostKeys, first.HostKeys) {
		t.Errorf("LastInstallation() after installing again = %+v, %v; want new host keys", again, err)
	}
}
