// Package provider implements the hrobot Terraform provider.
package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// DefaultEndpoint is the production Robot webservice URL.
const DefaultEndpoint = "https://robot-ws.your-server.de"

const (
	envUsername = "HROBOT_USERNAME"
	envPassword = "HROBOT_PASSWORD"
	envEndpoint = "HROBOT_ENDPOINT"
)

var _ provider.Provider = (*hrobotProvider)(nil)

type hrobotProvider struct {
	version string
}

// New returns a factory for the provider, as expected by providerserver.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &hrobotProvider{version: version}
	}
}

func (p *hrobotProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "hrobot"
	resp.Version = p.version
}

func (p *hrobotProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages Hetzner Robot resources: dedicated servers, SSH keys, vSwitches, firewalls and reverse DNS.",
		Attributes: map[string]schema.Attribute{
			"username": schema.StringAttribute{
				Description: "Robot webservice username. Can also be set with the " + envUsername + " environment variable.",
				Optional:    true,
			},
			"password": schema.StringAttribute{
				Description: "Robot webservice password. Can also be set with the " + envPassword + " environment variable.",
				Optional:    true,
				Sensitive:   true,
			},
			"endpoint": schema.StringAttribute{
				Description: "Robot webservice URL. Defaults to " + DefaultEndpoint +
					". Can also be set with the " + envEndpoint + " environment variable.",
				Optional: true,
			},
		},
	}
}

func (p *hrobotProvider) Configure(context.Context, provider.ConfigureRequest, *provider.ConfigureResponse) {
}

func (p *hrobotProvider) Resources(context.Context) []func() resource.Resource {
	return nil
}

func (p *hrobotProvider) DataSources(context.Context) []func() datasource.DataSource {
	return nil
}
