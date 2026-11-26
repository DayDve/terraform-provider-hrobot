package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

var _ datasource.DataSourceWithConfigValidators = (*sshKeyDataSource)(nil)

type sshKeyDataSource struct {
	client *client.Client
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
	return map[string]schema.Attribute{
		"fingerprint": schema.StringAttribute{
			MarkdownDescription: "MD5 fingerprint of the key.",
			Optional:            lookup,
			Computed:            true,
		},
		"name": schema.StringAttribute{
			MarkdownDescription: "Name of the key in Robot. Looking a key up by name requires the name to be unique.",
			Optional:            lookup,
			Computed:            true,
		},
		"public_key": schema.StringAttribute{
			MarkdownDescription: "Public key in OpenSSH format.",
			Computed:            true,
		},
	}
}

func (d *sshKeyDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("fingerprint"), path.MatchRoot("name")),
	}
}

func (d *sshKeyDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	d.client, _ = req.ProviderData.(*client.Client) // nil until the provider is configured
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

// findByName returns the only key with the given name: Robot does not keep names unique.
func (d *sshKeyDataSource) findByName(ctx context.Context, name string) (client.SSHKey, error) {
	keys, err := d.client.SSHKeys(ctx)
	if err != nil {
		return client.SSHKey{}, err
	}
	var found []client.SSHKey
	var fingerprints []string
	for _, k := range keys {
		if k.Name == name {
			found = append(found, k)
			fingerprints = append(fingerprints, k.Fingerprint)
		}
	}
	switch len(found) {
	case 0:
		return client.SSHKey{}, fmt.Errorf("no SSH key is named %q", name)
	case 1:
		return found[0], nil
	default:
		return client.SSHKey{}, fmt.Errorf("%d SSH keys are named %q (%s): look the key up by its fingerprint",
			len(found), name, strings.Join(fingerprints, ", "))
	}
}
