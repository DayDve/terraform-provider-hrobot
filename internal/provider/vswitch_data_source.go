// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

var _ datasource.DataSourceWithConfigValidators = (*vswitchDataSource)(nil)

type vswitchDataSource struct {
	dataSourceClient
}

// NewVSwitchDataSource returns the hrobot_vswitch data source.
func NewVSwitchDataSource() datasource.DataSource {
	return &vswitchDataSource{}
}

func (d *vswitchDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vswitch"
}

func (d *vswitchDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A vSwitch, found by its ID or its name.",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				MarkdownDescription: "ID of the vSwitch. Exactly one of `id` and `name` is needed.",
				Optional:            true,
				Computed:            true,
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the vSwitch, which has to be unique to look the vSwitch up by. " +
					"Exactly one of `id` and `name` is needed.",
				Optional: true,
				Computed: true,
			},
			"vlan":           computedInt64("VLAN ID."),
			"servers":        schema.SetAttribute{MarkdownDescription: vswitchServersDescription, ElementType: types.Int64Type, Computed: true},
			"cancelled":      schema.BoolAttribute{MarkdownDescription: vswitchCancelledDescription, Computed: true},
			"subnets":        schema.ListAttribute{MarkdownDescription: vswitchSubnetsDescription, ElementType: vswitchSubnetType, Computed: true},
			"cloud_networks": schema.ListAttribute{MarkdownDescription: vswitchCloudDescription, ElementType: vswitchCloudNetworkType, Computed: true},
		},
	}
}

func (d *vswitchDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *vswitchDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config vswitchModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := int(config.ID.ValueInt64())
	var err error
	if config.ID.IsNull() {
		id, err = d.findByName(ctx, config.Name.ValueString())
	}
	var v client.VSwitch
	if err == nil {
		v, err = d.client.VSwitch(ctx, id)
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to find vSwitch", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, vswitchFromAPI(ctx, &v, &resp.Diagnostics))...)
}

// findByName returns the ID of the only vSwitch with the given name.
func (d *vswitchDataSource) findByName(ctx context.Context, name string) (int, error) {
	all, err := d.client.VSwitches(ctx)
	if err != nil {
		return 0, err
	}
	v, err := findNamed(lookup{"vSwitch", "vSwitches", "ID"}, all, name, func(v *client.VSwitch) (string, string) {
		return v.Name, strconv.Itoa(v.ID)
	})
	return v.ID, err
}
