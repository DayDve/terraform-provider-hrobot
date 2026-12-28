// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

type serverProductsModel struct {
	Products map[string]productModel `tfsdk:"products"`
}

type productModel struct {
	Name        string       `tfsdk:"name"`
	Description []string     `tfsdk:"description"`
	Traffic     string       `tfsdk:"traffic"`
	Dists       []string     `tfsdk:"dists"`
	Locations   []string     `tfsdk:"locations"`
	Addons      []addonModel `tfsdk:"addons"`
}

type addonModel struct {
	ID   string `tfsdk:"id"`
	Name string `tfsdk:"name"`
	Min  int64  `tfsdk:"min"`
	Max  int64  `tfsdk:"max"`
}

func productFromAPI(p *client.Product) productModel {
	m := productModel{
		Name:        p.Name,
		Description: p.Description,
		Traffic:     p.Traffic,
		Dists:       p.Dists,
		Locations:   p.Locations,
		Addons:      make([]addonModel, len(p.Addons)),
	}
	for i, a := range p.Addons {
		m.Addons[i] = addonModel{ID: a.ID, Name: a.Name, Min: int64(a.Min), Max: int64(a.Max)}
	}
	return m
}

type serverProductsDataSource struct {
	dataSourceClient
}

// NewServerProductsDataSource returns the hrobot_server_products data source.
func NewServerProductsDataSource() datasource.DataSource {
	return &serverProductsDataSource{}
}

func (d *serverProductsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_products"
}

func (d *serverProductsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Standard server products that can be ordered. Ordering must be enabled in Robot: " +
			"Administration → Settings → Web Service Settings → Ordering.",
		Attributes: map[string]schema.Attribute{
			"products": schema.MapNestedAttribute{
				MarkdownDescription: "Products by ID. An ID is a variant of a product, e.g. `AX42-1`: " +
					"variants differ in their description.",
				Computed: true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":        computedString("Product name, e.g. `Dedicated Server AX42-1`."),
					"description": computedStrings("Hardware, one item per line."),
					"traffic":     computedString("Included traffic, e.g. `unlimited`."),
					"dists": computedStrings("Images Hetzner can install, e.g. `Debian 13 base`, and `Rescue system`, " +
						"which a server gets by leaving `dist` out."),
					"locations": computedStrings("Locations the product can be ordered in, e.g. `FSN1`."),
					"addons": schema.ListNestedAttribute{
						MarkdownDescription: "Addons that can be ordered with the product.",
						Computed:            true,
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"id":   computedString("Addon ID, e.g. `primary_ipv4`."),
							"name": computedString("Addon name."),
							"min":  computedInt64("How many times an order has to list the addon at least."),
							"max":  computedInt64("How many times an order can list the addon at most."),
						}},
					},
				}},
			},
		},
	}
}

func (d *serverProductsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	products, err := d.client.Products(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to list products", err.Error())
		return
	}
	model := serverProductsModel{Products: make(map[string]productModel, len(products))}
	for i := range products {
		model.Products[products[i].ID] = productFromAPI(&products[i])
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}
