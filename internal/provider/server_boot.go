// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

// Safety switches of the boot actions, see DESIGN.md.
const (
	envAllowReinstall = "HROBOT_ALLOW_SERVER_REINSTALL"
	envAllowReset     = "HROBOT_ALLOW_SERVER_RESET"
)

// Values of boot.
const (
	bootNormal = "normal"
	bootRescue = "rescue"
)

// rescueSystem is how Robot names the lack of an image; it is boot = "rescue" instead.
const rescueSystem = "Rescue system"

// The server boots a job within minutes; an installation goes on after that by itself.
const defaultUpdateTimeout = 30 * time.Minute

// outstandingKey marks in private state an installation that completes the order and is
// not done yet: the server is still in the rescue system it was delivered in.
const outstandingKey = "outstanding_installation"

// privateState is the private state of a resource, as requests and responses carry it.
type privateState interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

// installationOutstanding reports whether the installation that completes the order is not done yet.
func installationOutstanding(ctx context.Context, private privateState, diags *diag.Diagnostics) bool {
	value, more := private.GetKey(ctx, outstandingKey)
	diags.Append(more...)
	return len(value) > 0
}

// setOutstanding marks the installation that completes the order as outstanding, or done.
func setOutstanding(ctx context.Context, private privateState, on bool, diags *diag.Diagnostics) {
	var value []byte
	if on {
		value = []byte("true")
	}
	diags.Append(private.SetKey(ctx, outstandingKey, value)...)
}

// delivered returns the server as Terraform left it while its installation is outstanding:
// without an image, in the rescue system Robot delivered it in.
func delivered(m *managedServer) *managedServer {
	d := *m
	d.Dist, d.Boot, d.HostKeyFingerprints = types.StringNull(), types.StringValue(bootRescue), types.MapNull(types.StringType)
	return &d
}

// oneShot ends the description of an attribute that triggers an action on a delivered server.
// The state lacks dist and boot after import: nullable says the attribute is one of them.
func oneShot(env string, nullable bool) string {
	s := " On a delivered server a change needs `" + env + "=true`; without it the plan keeps the value in the " +
		"state, with a warning"
	if nullable {
		s += ", or fails where the state has none, as after import"
	}
	return s + ". Left out of the configuration, it keeps the value last applied."
}

// serverBootAttributes describe the one-shot installation and boot of a server.
func serverBootAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"dist": schema.StringAttribute{
			MarkdownDescription: "Image to install, e.g. `Ubuntu 24.04 LTS base` (`dists` of `hrobot_server_products`, " +
				"apart from `Rescue system`: leave `dist` out for it). It is installed once the server is delivered, " +
				"within the create timeout; an installation that create could not finish is done by the next apply, " +
				"with no switch needed. Without `dist` the server stays in the rescue system it is delivered in. " +
				"Changing it reinstalls the server: **the disks are wiped**." + oneShot(envAllowReinstall, true),
			Optional:   true,
			Computed:   true,
			Validators: []validator.String{stringvalidator.NoneOf(rescueSystem)},
		},
		"boot": schema.StringAttribute{
			MarkdownDescription: "`normal`, or `rescue` for the rescue system with `authorized_keys`. After the order it " +
				"is `normal` with a `dist` and `rescue` without one. Changing it, like installing, resets the server " +
				"by hardware, without shutting the system down, and drops boot jobs armed in the web interface." +
				oneShot(envAllowReset, true),
			Optional:   true,
			Computed:   true,
			Validators: []validator.String{stringvalidator.OneOf(bootNormal, bootRescue)},
		},
		"install_count": schema.Int64Attribute{
			MarkdownDescription: "Raising it installs `dist` again: **the disks are wiped**. It cannot be lowered, so " +
				"that rolling back a configuration never reinstalls." + oneShot(envAllowReinstall, false),
			Optional:   true,
			Computed:   true,
			Validators: []validator.Int64{int64validator.AtLeast(0)},
		},
		"host_key_fingerprints": schema.MapAttribute{
			MarkdownDescription: "SSH host key fingerprints of the system Robot installed last, by key type (`RSA`, " +
				"`ECDSA`, `ED25519`): SHA256 in base64, as `ssh-keygen -l` prints them after `SHA256:`. Robot " +
				"reports no public keys: compare the host key the server offers on the first SSH connection with " +
				"these. Null without `dist`. Right after the apply that installs they may be null or empty, if Robot " +
				"reports them late: a refresh fills them in. With `dist` in the state, an installation in the web " +
				"interface updates them; a system installed by `installimage`, or given new host keys, is not seen.",
			ElementType:   types.StringType,
			Computed:      true,
			PlanModifiers: []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
		},
	}
}

// planOrderBoot plans what an order installs and the boot it ends in.
func planOrderBoot(plan, config *managedServer, diags *diag.Diagnostics) {
	if config.Dist.IsNull() {
		plan.Dist = types.StringNull()
	}
	if config.InstallCount.IsNull() {
		plan.InstallCount = types.Int64Value(0)
	}
	if plan.Dist.IsUnknown() {
		return
	}
	boot := bootNormal
	if plan.Dist.IsNull() {
		boot = bootRescue
	}
	if !config.Boot.IsNull() && !config.Boot.IsUnknown() && config.Boot.ValueString() != boot {
		diags.AddAttributeError(path.Root("boot"), "Boot differs from the order",
			fmt.Sprintf("The order ends in boot = %q: an order with a dist installs it, one without boots the rescue system.", boot))
		return
	}
	plan.Boot = types.StringValue(boot)
}

// installs reports whether the plan installs dist.
func installs(plan, state *managedServer) bool {
	return !plan.Dist.IsNull() &&
		(!plan.Dist.Equal(state.Dist) || plan.InstallCount.ValueInt64() > state.InstallCount.ValueInt64())
}

// planBoot plans dist, boot and install_count of an existing server. Removed from the
// configuration they keep their state; changed, they plan an action when its switch
// allows it, and are ignored with a warning otherwise. An outstanding installation is
// planned without a switch: it completes the order.
func (r *serverResource) planBoot(ctx context.Context, plan, config, state *managedServer, outstanding bool, diags *diag.Diagnostics) {
	reinstall := envAllowReinstall // the switch an installation needs: none to complete an order
	if outstanding && !state.pending() {
		state, reinstall = delivered(state), ""
	}
	if config.Dist.IsNull() {
		plan.Dist = state.Dist
	}
	if config.Boot.IsNull() {
		plan.Boot = state.Boot
	}
	if config.InstallCount.IsNull() {
		plan.InstallCount = state.InstallCount
		if state.InstallCount.IsNull() { // imported
			plan.InstallCount = types.Int64Value(0)
		}
	}
	if plan.Dist.IsUnknown() || plan.Boot.IsUnknown() || plan.InstallCount.IsUnknown() {
		diags.AddError("Installation unknown when planning",
			"dist, boot and install_count decide on actions, so they must be known when planning.")
		return
	}
	install := installs(plan, state)
	switch {
	case !install && plan.Boot.Equal(state.Boot) && plan.InstallCount.Equal(state.InstallCount):
	case plan.InstallCount.ValueInt64() < state.InstallCount.ValueInt64():
		diags.AddAttributeError(path.Root("install_count"), "install_count lowered",
			"install_count only grows: raising it reinstalls, lowering it would reinstall on a roll back.")
	case !install && plan.Dist.IsNull() && plan.InstallCount.ValueInt64() > state.InstallCount.ValueInt64():
		diags.AddAttributeError(path.Root("install_count"), "Nothing to install", "install_count reinstalls dist, which is not set.")
	case install && config.Boot.ValueString() == bootRescue:
		diags.AddAttributeError(path.Root("boot"), "Installation into the rescue system",
			"An installation boots the image it installs: set boot to normal, or leave it out, and boot the rescue system in a later apply.")
	case install:
		if reinstall == "" {
			diags.AddWarning("Installation outstanding", fmt.Sprintf("Server %d is still in the rescue system it was "+
				"delivered in: this plan installs %s to complete the order, wiping the disks. If the server was installed "+
				"otherwise meanwhile, remove dist from the configuration instead.", state.ServerNumber.ValueInt64(), plan.Dist.ValueString()))
		}
		plan.Boot = types.StringValue(bootNormal)
		plan.HostKeyFingerprints = types.MapUnknown(types.StringType)
		r.planAction(ctx, plan, config, state, reinstall, fmt.Sprintf("installs %s, wiping the disks", plan.Dist.ValueString()), diags)
	case !plan.Boot.Equal(state.Boot):
		r.planAction(ctx, plan, config, state, envAllowReset, "boots it "+plan.Boot.ValueString()+" by a reset", diags)
	}
}

// planAction plans an installation or a reset of the server, or ignores it with a warning
// unless env allows it (an empty env needs no switch) or the server is still on order.
func (r *serverResource) planAction(ctx context.Context, plan, config, state *managedServer, env, action string, diags *diag.Diagnostics) {
	ignore := func(summary, detail string) {
		if !config.Dist.IsNull() && state.Dist.IsNull() || !config.Boot.IsNull() && state.Boot.IsNull() {
			diags.AddError(summary, detail+" The state has no dist or boot to keep instead (after import, or a dist "+
				"after an order without one): leave them out of the configuration until the change can be applied.")
			return
		}
		diags.AddWarning(summary, detail+" The change of dist, boot and install_count is ignored.")
		plan.Dist, plan.Boot, plan.InstallCount = state.Dist, state.Boot, state.InstallCount
		plan.HostKeyFingerprints = state.HostKeyFingerprints
	}
	switch {
	case state.pending():
		ignore("Server not delivered yet", fmt.Sprintf("Order %s is still pending.", state.TransactionID.ValueString()))
		return
	case env != "" && !r.allowed(env):
		ignore("Server action not allowed", fmt.Sprintf("This plan %s on server %d. Set %s=true to allow it.",
			action, state.ServerNumber.ValueInt64(), env))
		return
	}
	number := int(state.ServerNumber.ValueInt64())
	offered, err := r.client.ResetTypes(ctx, number)
	switch {
	case err != nil:
		diags.AddError("Failed to read the reset types", err.Error())
	case !slices.Contains(offered, client.ResetHardware):
		diags.AddError("Server cannot be reset", fmt.Sprintf("Server %d offers no hardware reset, only: %s.",
			number, strings.Join(offered, ", ")))
	}
	plan.AuthorizedKeys = config.AuthorizedKeys
	plan.Status = types.StringUnknown()
}

// applyBoot performs the installation or the reset planned for the server. An installation
// records the host key fingerprints of the new system.
func (r *serverResource) applyBoot(ctx context.Context, plan, state *managedServer, timeout time.Duration) diag.Diagnostics {
	var keys []string
	diags := plan.AuthorizedKeys.ElementsAs(ctx, &keys, false)
	number := int(state.ServerNumber.ValueInt64())
	var job string
	var arm func() error
	switch {
	case diags.HasError():
		return diags
	case installs(plan, state):
		job, arm = client.BootLinux, func() error { return r.client.ArmLinux(ctx, number, plan.Dist.ValueString(), keys) }
	case plan.Boot.Equal(state.Boot):
		return nil
	case plan.Boot.ValueString() == bootRescue:
		job, arm = client.BootRescue, func() error { return r.client.ArmRescue(ctx, number, keys) }
	}
	if err := r.disarm(ctx, number); err != nil {
		diags.AddError("Failed to disarm the boot jobs", err.Error())
		return diags
	}
	if arm != nil {
		if err := arm(); err != nil {
			diags.AddError("Failed to arm the "+job+" boot", err.Error())
			return diags
		}
	}
	if err := r.client.Reset(ctx, number, client.ResetHardware); err != nil {
		diags.AddError("Failed to reset the server", err.Error())
		return diags
	}
	if job == "" {
		return diags
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := r.client.WaitBootTaken(waitCtx, number, job); err != nil {
		diags.AddError("Server did not boot the "+job+" job", err.Error()+". The next apply repeats it.")
		return diags
	}
	if job == client.BootLinux {
		plan.HostKeyFingerprints = r.hostKeyFingerprints(ctx, number, &diags)
	}
	return diags
}

// hostKeyFingerprints reads the host key fingerprints of the last installation; null if
// Robot reports none yet, the next read fills them in.
func (r *serverResource) hostKeyFingerprints(ctx context.Context, number int, diags *diag.Diagnostics) types.Map {
	last, err := r.client.LastInstallation(ctx, number)
	if err != nil || last == nil || last.Active {
		if err != nil {
			diags.AddWarning("Failed to read the host keys", err.Error()+". The next read fills them in.")
		}
		return types.MapNull(types.StringType)
	}
	fingerprints, more := types.MapValueFrom(ctx, types.StringType, last.HostKeys)
	diags.Append(more...)
	return fingerprints
}

// installOrdered installs the image of the order on the delivered server, within the
// create timeout of ctx. It reports whether the image is installed; a failure only warns,
// since the server is bought: the next apply installs it.
func (r *serverResource) installOrdered(ctx context.Context, plan *managedServer, diags *diag.Diagnostics) bool {
	if plan.Dist.IsNull() || plan.pending() {
		plan.HostKeyFingerprints = types.MapNull(types.StringType)
		return plan.Dist.IsNull()
	}
	deadline, _ := ctx.Deadline()
	installDiags := r.applyBoot(ctx, plan, delivered(plan), time.Until(deadline))
	if !installDiags.HasError() {
		diags.Append(installDiags...)
		return true
	}
	plan.HostKeyFingerprints = types.MapNull(types.StringType)
	diags.AddWarning("Image not installed yet", fmt.Sprintf("Server %d is delivered in the rescue system, but "+
		"installing %s failed: %v. The next apply installs it; if the server is installed otherwise meanwhile, remove "+
		"dist from the configuration.", plan.ServerNumber.ValueInt64(), plan.Dist.ValueString(), summarize(installDiags)))
	return false
}

// summarize joins diagnostics into one line, for a message of another diagnostic.
func summarize(diags diag.Diagnostics) string {
	parts := make([]string, 0, len(diags))
	for _, d := range diags {
		parts = append(parts, d.Summary()+": "+d.Detail())
	}
	return strings.Join(parts, "; ")
}

// readInstallation takes in an installation Robot did since Terraform's last one: outside
// Terraform, or, while one is outstanding, the one that completes the order. It reports
// whether there was one.
func (r *serverResource) readInstallation(ctx context.Context, m *managedServer, outstanding bool, diags *diag.Diagnostics) bool {
	if m.pending() || m.Dist.IsNull() {
		return false
	}
	number := int(m.ServerNumber.ValueInt64())
	last, err := r.client.LastInstallation(ctx, number)
	if err != nil {
		diags.AddError("Failed to read the last installation", err.Error())
		return false
	}
	if last == nil || last.Active {
		return false
	}
	fingerprints, more := types.MapValueFrom(ctx, types.StringType, last.HostKeys)
	diags.Append(more...)
	known := !m.HostKeyFingerprints.IsNull() && len(m.HostKeyFingerprints.Elements()) > 0
	switch {
	case outstanding:
		if last.Dist != m.Dist.ValueString() {
			diags.AddWarning("Server installed outside Terraform", fmt.Sprintf("Robot installed %s on server %d instead "+
				"of the %s the order is to install: the state takes it in.", last.Dist, number, m.Dist.ValueString()))
		}
	case !known && last.Dist == m.Dist.ValueString(): // Terraform's installation, whose keys Robot reported late
		m.HostKeyFingerprints = fingerprints
		return false
	case fingerprints.Equal(m.HostKeyFingerprints):
		return false
	default:
		diags.AddWarning("Server installed outside Terraform", fmt.Sprintf("Robot installed %s on server %d since "+
			"Terraform's last installation: the state takes it in, with its new host keys.", last.Dist, number))
	}
	m.Dist, m.Boot, m.HostKeyFingerprints = types.StringValue(last.Dist), types.StringValue(bootNormal), fingerprints
	return true
}

// disarm disarms whatever is armed for the next boot, e.g. by an earlier attempt or in the
// web interface.
func (r *serverResource) disarm(ctx context.Context, number int) error {
	for _, job := range []string{client.BootLinux, client.BootRescue} {
		armed, err := r.client.BootArmed(ctx, number, job)
		if err != nil {
			return err
		}
		if armed {
			if err := r.client.DisarmBoot(ctx, number, job); err != nil {
				return err
			}
		}
	}
	return nil
}
