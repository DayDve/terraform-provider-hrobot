// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

// auctionProduct is the product of every server bought in the server auction.
const auctionProduct = "Server Auction"

// auctionServerModel is the model of hrobot_auction_server: a server bought in the server auction.
type auctionServerModel struct {
	ProductID types.Int64 `tfsdk:"product_id"`
	managedServer
}

// NewAuctionServerResource returns the hrobot_auction_server resource.
func NewAuctionServerResource() resource.Resource {
	return &serverResource{serverKind: serverKind{
		typeName:    "_auction_server",
		description: "A dedicated server ordered from the server auction.",
		orderKind:   client.AuctionOrder,
		attributes:  auctionOrderAttributes,
		newModel:    func() serverOrder { return new(auctionServerModel) },
	}}
}

func auctionOrderAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"product_id": schema.Int64Attribute{
			MarkdownDescription: "ID of the lot to order, as the server auction shows it. A lot the auction does not " +
				"list gives a warning, and the order fails if it is sold. Used by the order only: once ordered, the " +
				"lot is gone, and a change is ignored with a warning (another server is another resource). Not " +
				"checked after import.",
			Required:   true,
			Validators: []validator.Int64{int64validator.AtLeast(1)},
		},
	}
}

func (m *auctionServerModel) order() client.Order {
	return client.Order{ProductID: strconv.FormatInt(m.ProductID.ValueInt64(), 10)}
}

func (m *auctionServerModel) imported() bool {
	return m.ProductID.IsNull()
}

// planCreate warns about a lot the auction does not list, which the order would fail for, and
// fails the plan of an image no standard product offers: the auction lists only the rescue system.
func (m *auctionServerModel) planCreate(ctx context.Context, c *client.Client, diags *diag.Diagnostics) {
	if !m.ProductID.IsUnknown() {
		lot, err := c.AuctionLot(ctx, strconv.FormatInt(m.ProductID.ValueInt64(), 10))
		switch {
		case err != nil:
			diags.AddError("Failed to read the auction lot", err.Error())
		case lot == nil:
			diags.AddAttributeWarning(path.Root("product_id"), "Lot not in the auction", fmt.Sprintf("The server "+
				"auction of this account does not list lot %d: it may be sold, and then the order fails.", m.ProductID.ValueInt64()))
		}
	}
	if m.Dist.IsNull() || m.Dist.IsUnknown() {
		return
	}
	all, ok := products(ctx, c, diags)
	if !ok {
		return
	}
	var images []string
	for i := range all {
		images = append(images, all[i].Dists...)
	}
	slices.Sort(images)
	checkDist(m.Dist, slices.Compact(images), "The standard products offer", diags)
}

// planImported fails the plan of a server not bought in the auction.
func (m *auctionServerModel) planImported(ctx context.Context, state serverOrder, diags *diag.Diagnostics) {
	s := state.base()
	if product := s.Product.ValueString(); product != auctionProduct {
		diags.AddError("Not an auction server", fmt.Sprintf("Server %d is a %s, not a server of the auction: "+
			"import it as hrobot_server.", s.ServerNumber.ValueInt64(), product))
	}
	checkImportedAddons(ctx, m.base(), s, diags)
}

// planChange ignores a change of the lot, with a warning: the server stays.
func (m *auctionServerModel) planChange(state serverOrder, resp *resource.ModifyPlanResponse) bool {
	s := state.(*auctionServerModel)
	if !m.ProductID.IsUnknown() && !m.ProductID.Equal(s.ProductID) {
		resp.Diagnostics.AddAttributeWarning(path.Root("product_id"), "Lot change ignored", fmt.Sprintf("The server "+
			"is bought as lot %d, and the lot is gone: a change does nothing. Manage another server with another "+
			"resource.", s.ProductID.ValueInt64()))
	}
	m.ProductID = s.ProductID // also when unknown: the plan shows no lot change
	return false
}
