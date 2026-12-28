// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

// Package provider implements the hrobot Terraform provider.
package provider

import (
	"context"
	"os"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

// defaultEndpoint is the production Robot webservice URL.
const defaultEndpoint = "https://robot-ws.your-server.de"

const (
	envUsername = "HROBOT_USERNAME"
	envPassword = "HROBOT_PASSWORD"
	envEndpoint = "HROBOT_ENDPOINT"
)

var _ provider.Provider = (*hrobotProvider)(nil)

type hrobotProvider struct {
	version string
	// getenv reads the environment: the settings and the safety switches.
	getenv func(string) string
	// pollInterval of the client (see client.Config.PollInterval); zero for its default.
	pollInterval time.Duration
}

// New returns a factory for the provider, as expected by providerserver.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &hrobotProvider{version: version, getenv: os.Getenv}
	}
}

func (p *hrobotProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "hrobot"
	resp.Version = p.version
}

func (p *hrobotProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages Hetzner Robot resources: dedicated servers, SSH keys, vSwitches, firewalls and reverse DNS.",
		Attributes: map[string]schema.Attribute{
			"username": schema.StringAttribute{
				MarkdownDescription: "Robot webservice username." + envHint(envUsername, "Required unless set there."),
				Optional:            true,
			},
			"password": schema.StringAttribute{
				MarkdownDescription: "Robot webservice password." + envHint(envPassword, "Required unless set there."),
				Optional:            true,
				Sensitive:           true,
			},
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "Robot webservice URL." + envHint(envEndpoint, "Defaults to `"+defaultEndpoint+"`."),
				Optional:            true,
			},
		},
	}
}

// envHint tells the environment variable an attribute falls back to, and what applies when
// neither is set.
func envHint(env, unset string) string {
	return " Can also be set with the `" + env + "` environment variable. " + unset
}

func (p *hrobotProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var m providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}

	cfg, diags := resolveConfig(m, p.getenv)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	cfg.Version = p.version
	cfg.PollInterval = p.pollInterval
	c := client.New(cfg)
	resp.ResourceData = &resourceData{client: c, getenv: p.getenv}
	resp.DataSourceData = c
}

func (p *hrobotProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewSSHKeyResource,
		NewVSwitchResource,
		NewFirewallResource,
		NewRDNSResource,
		NewServerResource,
		NewAuctionServerResource,
	}
}

func (p *hrobotProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewSSHKeyDataSource,
		NewVSwitchDataSource,
		NewSSHKeysDataSource,
		NewServerDataSource,
		NewServersDataSource,
		NewServerProductsDataSource,
	}
}
