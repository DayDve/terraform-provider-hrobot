// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

// serverResourceModel is the model of hrobot_server: a server ordered from the standard products.
type serverResourceModel struct {
	ProductID types.String `tfsdk:"product_id"`
	Location  types.String `tfsdk:"location"`
	managedServer
}

// NewServerResource returns the hrobot_server resource.
func NewServerResource() resource.Resource {
	return &serverResource{serverKind: serverKind{
		typeName:    "_server",
		description: "A dedicated server ordered from the standard products.",
		orderKind:   client.StandardOrder,
		attributes:  standardOrderAttributes,
		newModel:    func() serverOrder { return new(serverResourceModel) },
	}}
}

func standardOrderAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"product_id": schema.StringAttribute{
			MarkdownDescription: "Product variant to order, e.g. `AX42-1` (see `hrobot_server_products`). " +
				"Changing it replaces the server: it is cancelled and a new one is ordered.",
			Required:   true,
			Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
		},
		"location": schema.StringAttribute{
			MarkdownDescription: "Location to order in, e.g. `FSN1`; required for products offered at several " +
				"locations. Changing it to another location than the server is in replaces the server; leaving it " +
				"out after the order does not.",
			Optional: true,
		},
	}
}

func (m *serverResourceModel) order() client.Order {
	return client.Order{ProductID: m.ProductID.ValueString(), Location: m.Location.ValueString()}
}

func (m *serverResourceModel) imported() bool {
	return m.ProductID.IsNull()
}

// planCreate fails the plan of an order whose product offers no such image. A product
// missing from the catalog is left to Robot, which refuses the order.
func (m *serverResourceModel) planCreate(ctx context.Context, c *client.Client, diags *diag.Diagnostics) {
	if m.Dist.IsNull() || m.Dist.IsUnknown() || m.ProductID.IsUnknown() {
		return
	}
	all, _ := products(ctx, c, diags)
	if i := slices.IndexFunc(all, func(p client.Product) bool { return p.ID == m.ProductID.ValueString() }); i >= 0 {
		checkDist(m.Dist, all[i].Dists, all[i].ID+" offers", diags)
	}
}

// variantSuffix is what a product ID adds to the product name a server reports: AX42-1 is an AX42.
var variantSuffix = regexp.MustCompile(`-\d+$`)

// planImported fails the plan when the configuration orders something else than the
// imported server is.
func (m *serverResourceModel) planImported(ctx context.Context, state serverOrder, diags *diag.Diagnostics) {
	s := state.base()
	product := s.Product.ValueString()
	if product == auctionProduct {
		diags.AddError("Auction server", fmt.Sprintf("Server %d was bought in the server auction: import it as "+
			"hrobot_auction_server.", s.ServerNumber.ValueInt64()))
		return
	}
	if id := m.ProductID; !id.IsUnknown() {
		base := variantSuffix.ReplaceAllString(id.ValueString(), "")
		if base != product && !strings.HasSuffix(base, " "+product) {
			diags.AddAttributeError(path.Root("product_id"), "Product differs from the imported server",
				fmt.Sprintf("Server %d is a %s, not a %s.", s.ServerNumber.ValueInt64(), product, id.ValueString()))
		}
	}
	if loc := m.Location; !loc.IsUnknown() && !loc.IsNull() && !inDatacenter(loc, s.Datacenter) {
		diags.AddAttributeError(path.Root("location"), "Location differs from the imported server",
			fmt.Sprintf("Server %d is in %s, not in %s.", s.ServerNumber.ValueInt64(), s.Datacenter.ValueString(), loc.ValueString()))
	}
	checkImportedAddons(ctx, m.base(), s, diags)
}

// planChange replaces the server when the product or the location changes.
func (m *serverResourceModel) planChange(state serverOrder, resp *resource.ModifyPlanResponse) bool {
	s := state.(*serverResourceModel)
	if !m.ProductID.Equal(s.ProductID) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("product_id"))
	}
	if locationChanged(m, s) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("location"))
	}
	return len(resp.RequiresReplace) > 0
}

// locationChanged reports whether the planned location moves the server. Setting the
// location the server is in, e.g. after ordering a product offered at one location
// only, or removing it does not.
func locationChanged(plan, state *serverResourceModel) bool {
	loc := plan.Location
	switch {
	case loc.IsNull(), loc.Equal(state.Location):
		return false
	case loc.IsUnknown(), state.Datacenter.IsNull(): // pending or unknown: it may differ
		return true
	default:
		return !inDatacenter(loc, state.Datacenter)
	}
}

// inDatacenter reports whether a data center such as FSN1-DC14 is at location FSN1.
func inDatacenter(location, datacenter types.String) bool {
	return strings.HasPrefix(datacenter.ValueString(), location.ValueString()+"-")
}
