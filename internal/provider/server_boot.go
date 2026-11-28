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

func oneShot(env string) string {
	return " Applied only with `" + env + "=true`, otherwise ignored with a warning; removed from the " +
		"configuration, the last value applied stays in state."
}

// serverBootAttributes describe the one-shot installation and boot of a server.
func serverBootAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"dist": schema.StringAttribute{
			MarkdownDescription: "Image to install, e.g. `Ubuntu 24.04 LTS base` (`dists` of `hrobot_server_products`); " +
				"without one the server is delivered in the rescue system. Changing it reinstalls the server: " +
				"**the disks are wiped**." + oneShot(envAllowReinstall),
			Optional:   true,
			Computed:   true,
			Validators: []validator.String{stringvalidator.NoneOf(rescueSystem)},
		},
		"boot": schema.StringAttribute{
			MarkdownDescription: "`normal`, or `rescue` for the rescue system with `authorized_keys`. After the order it " +
				"is `normal` with a `dist` and `rescue` without one. Changing it resets the server, like the reset " +
				"button of the web interface." + oneShot(envAllowReset),
			Optional:   true,
			Computed:   true,
			Validators: []validator.String{stringvalidator.OneOf(bootNormal, bootRescue)},
		},
		"install_count": schema.Int64Attribute{
			MarkdownDescription: "Raising it installs `dist` again: **the disks are wiped**. It cannot be lowered, so " +
				"that rolling back a configuration never reinstalls." + oneShot(envAllowReinstall),
			Optional:   true,
			Computed:   true,
			Validators: []validator.Int64{int64validator.AtLeast(0)},
		},
	}
}

// planOrderBoot plans what an order installs and the boot it ends in.
func planOrderBoot(plan, config *serverResourceModel, diags *diag.Diagnostics) {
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
func installs(plan, state *serverResourceModel) bool {
	return !plan.Dist.IsNull() &&
		(!plan.Dist.Equal(state.Dist) || plan.InstallCount.ValueInt64() > state.InstallCount.ValueInt64())
}

// planBoot plans dist, boot and install_count of an existing server. Removed from the
// configuration they keep their state; changed, they plan an action when its switch
// allows it, and are ignored with a warning otherwise.
func (r *serverResource) planBoot(ctx context.Context, plan, config, state *serverResourceModel, diags *diag.Diagnostics) {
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
	reinstall := installs(plan, state)
	switch {
	case !reinstall && plan.Boot.Equal(state.Boot) && plan.InstallCount.Equal(state.InstallCount):
	case plan.InstallCount.ValueInt64() < state.InstallCount.ValueInt64():
		diags.AddAttributeError(path.Root("install_count"), "install_count lowered",
			"install_count only grows: raising it reinstalls, lowering it would reinstall on a roll back.")
	case !reinstall && plan.Dist.IsNull() && plan.InstallCount.ValueInt64() > state.InstallCount.ValueInt64():
		diags.AddAttributeError(path.Root("install_count"), "Nothing to install", "install_count reinstalls dist, which is not set.")
	case reinstall && config.Boot.ValueString() == bootRescue:
		diags.AddAttributeError(path.Root("boot"), "Installation into the rescue system",
			"An installation boots the image it installs: set boot to normal, or leave it out, and boot the rescue system in a later apply.")
	case reinstall:
		plan.Boot = types.StringValue(bootNormal)
		r.planAction(ctx, plan, config, state, envAllowReinstall, fmt.Sprintf("installs %s, wiping the disks", plan.Dist.ValueString()), diags)
	case !plan.Boot.Equal(state.Boot):
		r.planAction(ctx, plan, config, state, envAllowReset, "boots it "+plan.Boot.ValueString()+" by a reset", diags)
	}
}

// planAction plans an installation or a reset of the server, or ignores it with a warning
// unless env allows it or the server is still on order.
func (r *serverResource) planAction(ctx context.Context, plan, config, state *serverResourceModel, env, action string, diags *diag.Diagnostics) {
	ignore := func(summary, detail string) {
		if !config.Dist.IsNull() && state.Dist.IsNull() || !config.Boot.IsNull() && state.Boot.IsNull() {
			diags.AddError(summary, detail+" The state has no dist or boot to keep instead (after import, or a dist "+
				"after an order without one): leave them out of the configuration until the change can be applied.")
			return
		}
		diags.AddWarning(summary, detail+" The change of dist, boot and install_count is ignored.")
		plan.Dist, plan.Boot, plan.InstallCount = state.Dist, state.Boot, state.InstallCount
	}
	switch {
	case state.pending():
		ignore("Server not delivered yet", fmt.Sprintf("Order %s is still pending.", state.TransactionID.ValueString()))
		return
	case !r.allowed(env):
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

// applyBoot performs the installation or the reset planned for the server.
func (r *serverResource) applyBoot(ctx context.Context, plan, state *serverResourceModel, timeout time.Duration) diag.Diagnostics {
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
	}
	return diags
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
