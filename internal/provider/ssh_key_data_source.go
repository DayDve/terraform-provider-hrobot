// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

var _ datasource.DataSourceWithConfigValidators = (*sshKeyDataSource)(nil)

type sshKeyDataSource struct {
	dataSourceClient
}

// NewSSHKeyDataSource returns the hrobot_ssh_key data source.
func NewSSHKeyDataSource() datasource.DataSource {
	return &sshKeyDataSource{}
}

func (d *sshKeyDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssh_key"
}

func (d *sshKeyDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An SSH public key stored in Robot, found by its fingerprint or its name.",
		Attributes:          sshKeyDataSourceAttributes(true),
	}
}

// sshKeyDataSourceAttributes describes a key in data sources. With lookup, the key is
// looked up by the fingerprint or the name given in the configuration.
func sshKeyDataSourceAttributes(lookup bool) map[string]schema.Attribute {
	fingerprint, name := "MD5 fingerprint of the key.", "Name of the key in Robot."
	if lookup {
		fingerprint += " Exactly one of `fingerprint` and `name` is needed."
		name += " It has to be unique to look the key up by. Exactly one of `fingerprint` and `name` is needed."
	}
	return map[string]schema.Attribute{
		"fingerprint": schema.StringAttribute{
			MarkdownDescription: fingerprint,
			Optional:            lookup,
			Computed:            true,
		},
		"name": schema.StringAttribute{
			MarkdownDescription: name,
			Optional:            lookup,
			Computed:            true,
		},
		"public_key": computedString("Public key in OpenSSH format."),
	}
}

func (d *sshKeyDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("fingerprint"), path.MatchRoot("name")),
	}
}

func (d *sshKeyDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config sshKeyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var key client.SSHKey
	var err error
	if config.Fingerprint.IsNull() {
		key, err = d.findByName(ctx, config.Name.ValueString())
	} else {
		key, err = d.client.SSHKey(ctx, config.Fingerprint.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to find SSH key", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, sshKeyFromAPI(key))...)
}

// findByName returns the only key with the given name.
func (d *sshKeyDataSource) findByName(ctx context.Context, name string) (client.SSHKey, error) {
	keys, err := d.client.SSHKeys(ctx)
	if err != nil {
		return client.SSHKey{}, err
	}
	return findNamed(lookup{"SSH key", "SSH keys", "fingerprint"}, keys, name, func(k *client.SSHKey) (string, string) {
		return k.Name, k.Fingerprint
	})
}
