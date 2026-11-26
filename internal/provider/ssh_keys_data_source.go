package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

type sshKeysModel struct {
	Keys []sshKeyModel `tfsdk:"keys"`
}

type sshKeysDataSource struct {
	client *client.Client
}

// NewSSHKeysDataSource returns the hrobot_ssh_keys data source.
func NewSSHKeysDataSource() datasource.DataSource {
	return &sshKeysDataSource{}
}

func (d *sshKeysDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssh_keys"
}

func (d *sshKeysDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "All SSH public keys stored in Robot.",
		Attributes: map[string]schema.Attribute{
			"keys": schema.ListNestedAttribute{
				MarkdownDescription: "The keys, ordered as Robot lists them.",
				Computed:            true,
				NestedObject:        schema.NestedAttributeObject{Attributes: sshKeyDataSourceAttributes(false)},
			},
		},
	}
}

func (d *sshKeysDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	d.client, _ = req.ProviderData.(*client.Client) // nil until the provider is configured
}

func (d *sshKeysDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	keys, err := d.client.SSHKeys(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Failed to list SSH keys", err.Error())
		return
	}
	model := sshKeysModel{Keys: make([]sshKeyModel, len(keys))}
	for i, k := range keys {
		model.Keys[i] = sshKeyFromAPI(k)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}
