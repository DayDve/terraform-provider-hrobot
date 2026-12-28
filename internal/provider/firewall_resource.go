// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*firewallResource)(nil)
	_ resource.ResourceWithImportState = (*firewallResource)(nil)
)

// defaultFirewallTimeout bounds waiting for Robot to apply a configuration, which takes it
// half a minute.
const defaultFirewallTimeout = 10 * time.Minute

type firewallModel struct {
	ServerNumber    types.Int64    `tfsdk:"server_number"`
	Status          types.String   `tfsdk:"status"`
	FilterIPv6      types.Bool     `tfsdk:"filter_ipv6"`
	HetznerServices types.Bool     `tfsdk:"hetzner_services"`
	Input           types.List     `tfsdk:"input"`
	Output          types.List     `tfsdk:"output"`
	Timeouts        timeouts.Value `tfsdk:"timeouts"`
}

type firewallResource struct {
	resourceData
}

// NewFirewallResource returns the hrobot_firewall resource.
func NewFirewallResource() resource.Resource {
	return &firewallResource{}
}

func (r *firewallResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall"
}

func (r *firewallResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	rules := func(direction string) schema.ListNestedAttribute {
		return schema.ListNestedAttribute{
			MarkdownDescription: "Rules for " + direction + " packets, applied top down: the first rule that matches " +
				"decides, and a packet no rule matches is discarded. At most 10; none when left out.",
			NestedObject: schema.NestedAttributeObject{
				Attributes: firewallRuleAttributes(),
				Validators: []validator.Object{firewallRuleValidator{}},
			},
			Optional:   true,
			Computed:   true,
			Default:    listdefault.StaticValue(types.ListValueMust(firewallRuleType, []attr.Value{})),
			Validators: []validator.List{listvalidator.SizeAtMost(10)},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The firewall of a dedicated server, filtering at its switch port, vSwitch traffic " +
			"included. Robot sets up a firewall that lets everything pass. Creating replaces it, but fails for one " +
			"set up otherwise, which is to be imported instead: one with rules other than accepting everything " +
			"(even while disabled), active without rules for a direction, or filtering IPv6. Destroying clears the rules and disables the firewall: the server is no " +
			"longer filtered. Import with the server number as the ID.",
		Attributes: map[string]schema.Attribute{
			"server_number": schema.Int64Attribute{
				MarkdownDescription: "Number of the server. Changing it replaces the resource.",
				Required:            true,
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "`active` (the default) or `disabled`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(client.FirewallActive),
				Validators:          []validator.String{stringvalidator.OneOf(client.FirewallActive, client.FirewallDisabled)},
			},
			"filter_ipv6": schema.BoolAttribute{
				MarkdownDescription: "Whether IPv6 is filtered too, false by default: without it, IPv6 passes.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"hetzner_services": schema.BoolAttribute{
				MarkdownDescription: "Whether incoming packets of Hetzner services (rescue system, DHCP, DNS, " +
					"monitoring) pass, true by default. Their answers need outgoing rules.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(true),
			},
			"input":  rules("incoming"),
			"output": rules("outgoing"),
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{
				Create: true, Update: true, Delete: true,
				CreateDescription: firewallTimeoutDescription, UpdateDescription: firewallTimeoutDescription,
				DeleteDescription: firewallTimeoutDescription,
			}),
		},
	}
}

const firewallTimeoutDescription = "How long to wait for Robot to apply the configuration, 10m by default."

func (r *firewallResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	timeout, diags := plan.Timeouts.Create(ctx, defaultFirewallTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	number := plan.ServerNumber.ValueInt64()
	current, err := r.client.WaitFirewall(ctx, int(number))
	if err != nil {
		resp.Diagnostics.AddError("Failed to read firewall", err.Error())
		return
	}
	if filters(&current) {
		resp.Diagnostics.AddError("Firewall set up outside Terraform", fmt.Sprintf("The firewall of server %d "+
			"filters traffic. Import it instead: creating would replace its configuration, and destroying clear it.",
			number))
		return
	}
	r.apply(ctx, &plan, &resp.State, &resp.Diagnostics)
}

func (r *firewallResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state firewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fw, err := r.client.WaitFirewall(ctx, int(state.ServerNumber.ValueInt64()))
	switch {
	case client.IsNotFound(err): // the server is gone
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Failed to read firewall", err.Error())
		return
	}
	state.Status = types.StringValue(fw.Status)
	state.FilterIPv6, state.HetznerServices = types.BoolValue(fw.FilterIPv6), types.BoolValue(fw.HetznerServices)
	state.Input = rulesFromAPI(ctx, fw.Rules.Input, state.Input, &resp.Diagnostics)
	state.Output = rulesFromAPI(ctx, fw.Rules.Output, state.Output, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *firewallResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan firewallModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	timeout, diags := plan.Timeouts.Update(ctx, defaultFirewallTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r.apply(ctx, &plan, &resp.State, &resp.Diagnostics)
}

// apply sends the planned configuration and waits until Robot has applied it. The state
// takes the plan once Robot accepts it, also when waiting fails: Robot applies it anyway.
// How Robot echoes addresses and ports is left to the next read.
func (r *firewallResource) apply(ctx context.Context, plan *firewallModel, state *tfsdk.State, diags *diag.Diagnostics) {
	var input, output []firewallRule
	diags.Append(plan.Input.ElementsAs(ctx, &input, false)...)
	diags.Append(plan.Output.ElementsAs(ctx, &output, false)...)
	if diags.HasError() {
		return
	}
	number := int(plan.ServerNumber.ValueInt64())
	err := r.client.SetFirewall(ctx, number, &client.Firewall{
		Status:          plan.Status.ValueString(),
		FilterIPv6:      plan.FilterIPv6.ValueBool(),
		HetznerServices: plan.HetznerServices.ValueBool(),
		Rules:           client.FirewallRules{Input: firewallRulesToAPI(input), Output: firewallRulesToAPI(output)},
	})
	if err != nil {
		diags.AddError("Failed to apply firewall", err.Error())
		return
	}
	diags.Append(state.Set(ctx, plan)...)
	if _, err := r.client.WaitFirewall(ctx, number); err != nil {
		diags.AddError("Failed to apply firewall", err.Error())
	}
}

func (r *firewallResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state firewallModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	timeout, diags := state.Timeouts.Delete(ctx, defaultFirewallTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	number := int(state.ServerNumber.ValueInt64())
	if err := r.clear(ctx, number); err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Failed to clear firewall", err.Error())
	}
}

// clear clears the configuration of a firewall, and disables it if Robot leaves it active:
// with no rule, it would discard everything.
func (r *firewallResource) clear(ctx context.Context, number int) error {
	err := r.client.ClearFirewall(ctx, number)
	if err != nil {
		return err
	}
	fw, err := r.client.WaitFirewall(ctx, number)
	if err != nil || fw.Status != client.FirewallActive {
		return err
	}
	fw.Status = client.FirewallDisabled
	if err := r.client.SetFirewall(ctx, number, &fw); err != nil {
		return err
	}
	_, err = r.client.WaitFirewall(ctx, number)
	return err
}

func (r *firewallResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if number, ok := importNumber(req.ID, "a server number", &resp.Diagnostics); ok {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_number"), number)...)
	}
}

// rulesFromAPI converts rules Robot reports into a list, keeping the form of addresses of
// the rules in state.
func rulesFromAPI(ctx context.Context, rules []client.FirewallRule, state types.List, diags *diag.Diagnostics) types.List {
	var prior []firewallRule
	if !state.IsNull() {
		diags.Append(state.ElementsAs(ctx, &prior, false)...)
	}
	list, d := types.ListValueFrom(ctx, firewallRuleType, firewallRulesFromAPI(rules, prior))
	diags.Append(d...)
	return list
}
