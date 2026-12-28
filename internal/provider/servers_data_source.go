// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
)

type serversModel struct {
	Servers []serverModel `tfsdk:"servers"`
}

type serversDataSource struct {
	dataSourceClient
}

// NewServersDataSource returns the hrobot_servers data source.
func NewServersDataSource() datasource.DataSource {
	return &serversDataSource{}
}

func (d *serversDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_servers"
}

func (d *serversDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "All dedicated servers of the account.",
		Attributes: map[string]schema.Attribute{
			"servers": schema.ListNestedAttribute{
				MarkdownDescription: "The servers, ordered as Robot lists them.",
				Computed:            true,
				NestedObject:        schema.NestedAttributeObject{Attributes: serverDataSourceAttributes(false)},
			},
		},
	}
}

func (d *serversDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	servers, err := d.client.Servers(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to list servers", err.Error())
		return
	}
	model := serversModel{Servers: make([]serverModel, len(servers))}
	for i := range servers {
		model.Servers[i] = serverFromAPI(&servers[i])
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}
