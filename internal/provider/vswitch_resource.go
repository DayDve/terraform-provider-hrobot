// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*vswitchResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*vswitchResource)(nil)
	_ resource.ResourceWithImportState = (*vswitchResource)(nil)
)

// defaultVSwitchTimeout bounds waiting for Robot to unlock a vSwitch and for its servers.
const defaultVSwitchTimeout = 15 * time.Minute

// vswitchModel is a vSwitch as the resource and the data source describe it.
type vswitchModel struct {
	ID            types.Int64  `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	VLAN          types.Int64  `tfsdk:"vlan"`
	Servers       types.Set    `tfsdk:"servers"`
	Cancelled     types.Bool   `tfsdk:"cancelled"`
	Subnets       types.List   `tfsdk:"subnets"`
	CloudNetworks types.List   `tfsdk:"cloud_networks"`
}

type vswitchResourceModel struct {
	vswitchModel
	Timeouts timeouts.Value `tfsdk:"timeouts"`
}

type vswitchSubnet struct {
	IP      string `tfsdk:"ip"`
	Mask    int64  `tfsdk:"mask"`
	Gateway string `tfsdk:"gateway"`
}

type vswitchCloudNetwork struct {
	ID int64 `tfsdk:"id"`
	vswitchSubnet
}

var (
	vswitchSubnetType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"ip": types.StringType, "mask": types.Int64Type, "gateway": types.StringType,
	}}
	vswitchCloudNetworkType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"id": types.Int64Type, "ip": types.StringType, "mask": types.Int64Type, "gateway": types.StringType,
	}}
)

// vswitchConnectDescription describes the servers of the resource.
const vswitchConnectDescription = "Numbers of the servers to connect, e.g. `[hrobot_server.app.server_number]`; " +
	"none when left out, so an imported vSwitch loses its servers unless they are listed. A server ordered by an " +
	"earlier apply and not delivered yet (`server_number` null) fails the plan. Apply waits until Robot has " +
	"connected and disconnected them, and fails for a server Robot failed to connect: after an update the next " +
	"plan connects it again; after create the vSwitch is tainted, and the next apply replaces it."

// Descriptions the resource and the data source share.
const (
	vswitchServersDescription = "Numbers of the servers in the vSwitch. A server Robot failed to connect is not " +
		"counted."
	vswitchCancelledDescription = "Whether the vSwitch is cancelled at a later date."
	vswitchSubnetsDescription   = "Subnets ordered for the vSwitch: `ip`, `mask` (the prefix length, e.g. 24) and `gateway`."
	vswitchTimeoutDescription   = "How long to wait for Robot, 15m by default: it locks a vSwitch for a while " +
		"after every change, and connects and disconnects servers in the background."
	vswitchCloudDescription = "Hetzner Cloud networks coupled to the vSwitch (in the Hetzner Console or with " +
		"the `hcloud` provider): `id` of the network, and `ip`, `mask` (the prefix length) and `gateway` of its " +
		"subnet for the vSwitch."
)

// vswitchFromAPI describes a vSwitch read with its servers.
func vswitchFromAPI(ctx context.Context, v *client.VSwitch, diags *diag.Diagnostics) vswitchModel {
	members := []int64{}
	for _, s := range v.Servers {
		if s.Status != client.VSwitchServerFailed {
			members = append(members, int64(s.Number))
		}
	}
	subnets := make([]vswitchSubnet, len(v.Subnets))
	for i, n := range v.Subnets {
		subnets[i] = vswitchSubnet{IP: n.IP, Mask: int64(n.Mask), Gateway: n.Gateway}
	}
	clouds := make([]vswitchCloudNetwork, len(v.CloudNetworks))
	for i, n := range v.CloudNetworks {
		clouds[i] = vswitchCloudNetwork{ID: int64(n.ID), vswitchSubnet: vswitchSubnet{IP: n.IP, Mask: int64(n.Mask), Gateway: n.Gateway}}
	}
	m := vswitchModel{
		ID:        types.Int64Value(int64(v.ID)),
		Name:      types.StringValue(v.Name),
		VLAN:      types.Int64Value(int64(v.VLAN)),
		Cancelled: types.BoolValue(v.Cancelled),
	}
	var d diag.Diagnostics
	m.Servers, d = types.SetValueFrom(ctx, types.Int64Type, members)
	diags.Append(d...)
	m.Subnets, d = types.ListValueFrom(ctx, vswitchSubnetType, subnets)
	diags.Append(d...)
	m.CloudNetworks, d = types.ListValueFrom(ctx, vswitchCloudNetworkType, clouds)
	diags.Append(d...)
	return m
}

type vswitchResource struct {
	resourceData
}

// NewVSwitchResource returns the hrobot_vswitch resource.
func NewVSwitchResource() resource.Resource {
	return &vswitchResource{}
}

func (r *vswitchResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vswitch"
}

func (r *vswitchResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.List{listplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A vSwitch: a VLAN between dedicated servers, and with Hetzner Cloud networks. " +
			"Destroying cancels it at once; one cancelled at a later date in Robot just leaves the state, with a " +
			"warning. Import with the vSwitch ID.",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				MarkdownDescription: "ID of the vSwitch.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the vSwitch. Robot does not keep names unique.",
				Required:            true,
			},
			"vlan": schema.Int64Attribute{
				MarkdownDescription: "VLAN ID, 4000 to 4091. A server cannot be in two vSwitches with the same VLAN. " +
					"Changed in place: the servers cannot reach each other over the vSwitch until their VLAN " +
					"interfaces are reconfigured.",
				Required:   true,
				Validators: []validator.Int64{int64validator.Between(4000, 4091)},
			},
			"servers": schema.SetAttribute{
				MarkdownDescription: vswitchConnectDescription,
				ElementType:         types.Int64Type,
				Optional:            true,
				Computed:            true,
				Default:             setdefault.StaticValue(types.SetValueMust(types.Int64Type, []attr.Value{})),
				Validators:          []validator.Set{setvalidator.ValueInt64sAre(int64validator.AtLeast(1))},
			},
			"cancelled": schema.BoolAttribute{
				MarkdownDescription: vswitchCancelledDescription,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"subnets": schema.ListAttribute{
				MarkdownDescription: vswitchSubnetsDescription,
				ElementType:         vswitchSubnetType,
				Computed:            true,
				PlanModifiers:       keep,
			},
			"cloud_networks": schema.ListAttribute{
				MarkdownDescription: vswitchCloudDescription,
				ElementType:         vswitchCloudNetworkType,
				Computed:            true,
				PlanModifiers:       keep,
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{
				Create: true, Update: true, Delete: true,
				CreateDescription: vswitchTimeoutDescription, UpdateDescription: vswitchTimeoutDescription,
				DeleteDescription: vswitchTimeoutDescription,
			}),
		},
	}
}

// ModifyPlan fails a plan with a server not delivered yet and warns of a cancellation.
func (r *vswitchResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var servers types.Set
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("servers"), &servers)...)
	if slices.ContainsFunc(servers.Elements(), attr.Value.IsNull) {
		resp.Diagnostics.AddAttributeError(path.Root("servers"), "Server not delivered",
			"A server ordered but not delivered yet has no number. Apply again once it is delivered.")
	}
	if req.State.Raw.IsNull() {
		return
	}
	var state vswitchResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if state.Cancelled.ValueBool() {
		resp.Diagnostics.AddWarning("vSwitch cancelled outside Terraform", fmt.Sprintf("vSwitch %d is cancelled "+
			"in Robot. It leaves the state once Robot deletes it.", state.ID.ValueInt64()))
	}
}

func (r *vswitchResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vswitchResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	timeout, diags := plan.Timeouts.Create(ctx, defaultVSwitchTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	name, vlan := plan.Name.ValueString(), plan.VLAN.ValueInt64()
	v, err := r.client.CreateVSwitch(ctx, name, int(vlan))
	if err != nil {
		detail := err.Error()
		if !client.IsAPIError(err) {
			detail += fmt.Sprintf(". Robot may have created the vSwitch anyway: if it lists one named %q with "+
				"VLAN %d now, import it.", name, vlan)
		}
		resp.Diagnostics.AddError("Failed to create vSwitch", detail)
		return
	}
	state := vswitchResourceModel{vswitchModel: vswitchFromAPI(ctx, &v, &resp.Diagnostics), Timeouts: plan.Timeouts}
	r.setServers(ctx, &state, plan.Servers, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *vswitchResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vswitchResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	v, err := r.client.VSwitch(ctx, int(state.ID.ValueInt64()))
	switch {
	case client.IsNotFound(err):
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Failed to read vSwitch", err.Error())
		return
	}
	state.vswitchModel = vswitchFromAPI(ctx, &v, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *vswitchResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vswitchResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	timeout, diags := plan.Timeouts.Update(ctx, defaultVSwitchTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var name *string
	var vlan *int
	if !plan.Name.Equal(state.Name) {
		name = plan.Name.ValueStringPointer()
	}
	if !plan.VLAN.Equal(state.VLAN) {
		vlan = new(int(plan.VLAN.ValueInt64()))
	}
	if name != nil || vlan != nil {
		if err := r.client.UpdateVSwitch(ctx, int(state.ID.ValueInt64()), name, vlan); err != nil {
			resp.Diagnostics.AddError("Failed to update vSwitch", err.Error())
			resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
			return
		}
	}
	// What else Robot reports is left to the next read: the plan has the state's.
	state.Name, state.VLAN, state.Timeouts = plan.Name, plan.VLAN, plan.Timeouts
	r.setServers(ctx, &state, plan.Servers, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// setServers connects and disconnects servers of a vSwitch so that want are its members,
// waits for Robot, and sets the members in state to those Robot reports then. It fails for
// a server Robot did not connect.
func (r *vswitchResource) setServers(ctx context.Context, state *vswitchResourceModel, want types.Set, diags *diag.Diagnostics) {
	var have, wanted []int64
	diags.Append(state.Servers.ElementsAs(ctx, &have, false)...)
	diags.Append(want.ElementsAs(ctx, &wanted, false)...)
	gone, added := missing(have, wanted), missing(wanted, have)
	if diags.HasError() || len(gone)+len(added) == 0 {
		return
	}
	id := int(state.ID.ValueInt64())
	var err error
	if len(gone) > 0 {
		err = r.client.RemoveVSwitchServers(ctx, id, gone)
	}
	if len(added) > 0 && err == nil {
		err = r.client.AddVSwitchServers(ctx, id, added)
	}
	if err != nil {
		diags.AddError("Failed to change the servers of the vSwitch", err.Error())
	}
	v, err := r.client.WaitVSwitch(ctx, id)
	if err != nil { // the state keeps the members it had: the next read finds out
		diags.AddError("Failed to read vSwitch", err.Error())
		return
	}
	state.Servers = vswitchFromAPI(ctx, &v, diags).Servers
	var members []int64
	diags.Append(state.Servers.ElementsAs(ctx, &members, false)...)
	for _, n := range missing(wanted, members) {
		diags.AddError("Server not connected", fmt.Sprintf("Robot did not connect server %d to vSwitch %d. "+
			"The next apply tries again.", n, id))
	}
}

// missing returns the numbers of want that are not in have, as server numbers.
func missing(want, have []int64) []int {
	var out []int
	for _, n := range want {
		if !slices.Contains(have, n) {
			out = append(out, int(n))
		}
	}
	return out
}

func (r *vswitchResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vswitchResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	timeout, diags := state.Timeouts.Delete(ctx, defaultVSwitchTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	switch err := r.client.CancelVSwitch(ctx, int(state.ID.ValueInt64())); {
	case client.IsAlreadyCancelled(err):
		resp.Diagnostics.AddWarning("vSwitch already cancelled", fmt.Sprintf("vSwitch %d is cancelled at a later "+
			"date: Robot deletes it then.", state.ID.ValueInt64()))
	case err != nil && !client.IsNotFound(err):
		resp.Diagnostics.AddError("Failed to cancel vSwitch", err.Error())
	}
}

func (r *vswitchResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if id, ok := importNumber(req.ID, "a vSwitch ID", &resp.Diagnostics); ok {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	}
}
