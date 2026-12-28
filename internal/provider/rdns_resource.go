// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*rdnsResource)(nil)
	_ resource.ResourceWithImportState = (*rdnsResource)(nil)
)

var hostNamePattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

type rdnsModel struct {
	IP  types.String `tfsdk:"ip"`
	PTR types.String `tfsdk:"ptr"`
}

type rdnsResource struct {
	resourceData
}

// NewRDNSResource returns the hrobot_rdns resource.
func NewRDNSResource() resource.Resource {
	return &rdnsResource{}
}

func (r *rdnsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_rdns"
}

func (r *rdnsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The reverse DNS entry (PTR record) of an IP address of the account. Creating sets it " +
			"where there is none, as for most IPv6 addresses, and replaces the PTR Hetzner sets up for an IPv4 " +
			"address, `static.<reversed address>.clients.your-server.de`; it fails for a PTR set otherwise, which is " +
			"to be imported. Destroying restores the PTR Hetzner sets up for IPv4, and deletes the entry of an IPv6 " +
			"address. Import with the IP address as the ID, in any spelling.",
		Attributes: map[string]schema.Attribute{
			"ip": schema.StringAttribute{
				MarkdownDescription: "IP address: IPv4, or any address of an IPv6 subnet of the account, written as " +
					"Robot writes it (IPv6 compressed, lower case). Changing it replaces the resource.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{addressValidator{
					"must be an IP address as Robot writes it, e.g. 203.0.113.1 or 2001:db8::1",
					func(s string) bool { a, ok := parseAddr(s); return ok && a.String() == s },
				}},
			},
			"ptr": schema.StringAttribute{
				MarkdownDescription: "Fully qualified host name the address points to, lower case without a trailing " +
					"dot, e.g. `app.example.com`.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(253),
					stringvalidator.RegexMatches(hostNamePattern, "must be a fully qualified lower-case host name without a trailing dot"),
				},
			},
		},
	}
}

func (r *rdnsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan rdnsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ip := plan.IP.ValueString()
	a, _ := parseAddr(ip)
	current, err := r.client.RDNS(ctx, ip)
	switch {
	case err != nil && !client.IsNotFound(err):
		resp.Diagnostics.AddError("Failed to read reverse DNS entry", err.Error())
		return
	case err == nil && current.PTR != "" && !isHetznerPTR(a, current.PTR):
		resp.Diagnostics.AddError("Reverse DNS entry set outside Terraform", fmt.Sprintf("%s points to %s, not "+
			"to what Hetzner sets up. Import it instead: creating would replace it, and destroying would not restore it.",
			ip, current.PTR))
		return
	}
	if _, err := r.client.SetRDNS(ctx, ip, plan.PTR.ValueString()); err != nil {
		resp.Diagnostics.AddError("Failed to set reverse DNS entry", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *rdnsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state rdnsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	entry, err := r.client.RDNS(ctx, state.IP.ValueString())
	switch {
	case client.IsNotFound(err) || err == nil && entry.PTR == "": // no entry, or the address is gone
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Failed to read reverse DNS entry", err.Error())
		return
	}
	state.PTR = types.StringValue(entry.PTR)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *rdnsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan rdnsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.SetRDNS(ctx, plan.IP.ValueString(), plan.PTR.ValueString()); err != nil {
		resp.Diagnostics.AddError("Failed to set reverse DNS entry", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete restores what Hetzner sets up: its PTR for IPv4, no entry for IPv6.
func (r *rdnsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state rdnsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ip := state.IP.ValueString()
	var err error
	if a, _ := parseAddr(ip); a.Is4() {
		_, err = r.client.SetRDNS(ctx, ip, hetznerPTR(a))
	} else {
		err = r.client.DeleteRDNS(ctx, ip)
	}
	if err != nil && !client.IsNotFound(err) { // the address is gone
		resp.Diagnostics.AddError("Failed to restore reverse DNS entry", err.Error())
	}
}

func (r *rdnsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	a, ok := parseAddr(req.ID)
	if !ok {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("%q is not an IP address.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("ip"), a.String())...)
}

// parseAddr parses an address Robot may know: no zone, no IPv4 written as IPv6.
func parseAddr(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(s)
	return a, err == nil && a.Zone() == "" && !a.Is4In6()
}

// hetznerPTR is the PTR Hetzner sets up for an IPv4 address.
func hetznerPTR(a netip.Addr) string {
	b := a.As4()
	return fmt.Sprintf("static.%d.%d.%d.%d.clients.your-server.de", b[3], b[2], b[1], b[0])
}

// isHetznerPTR reports whether ptr is a PTR Hetzner sets up for an IPv4 address: the current
// form, or an older one with the address joined by dashes (its order unknown, so either).
// IPv6 addresses get none.
func isHetznerPTR(a netip.Addr, ptr string) bool {
	if !a.Is4() {
		return false
	}
	b := a.As4()
	dashed := func(w, x, y, z byte) string {
		return fmt.Sprintf("static.%d-%d-%d-%d.clients.your-server.de", w, x, y, z)
	}
	return ptr == hetznerPTR(a) || ptr == dashed(b[0], b[1], b[2], b[3]) || ptr == dashed(b[3], b[2], b[1], b[0])
}
