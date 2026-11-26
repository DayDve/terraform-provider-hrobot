package provider

import (
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// providerModel maps the provider block.
type providerModel struct {
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
	Endpoint types.String `tfsdk:"endpoint"`
}

// providerConfig is the resolved provider configuration.
type providerConfig struct {
	Username string
	Password string
	Endpoint string
}

// resolveConfig merges the provider block with the environment.
// Precedence: attribute, then environment variable, then default.
func resolveConfig(m providerModel, getenv func(string) string) (providerConfig, diag.Diagnostics) {
	cfg := providerConfig{Endpoint: defaultEndpoint}
	var diags diag.Diagnostics

	settings := []struct {
		attr  string
		env   string
		value types.String
		dst   *string
	}{
		{"username", envUsername, m.Username, &cfg.Username},
		{"password", envPassword, m.Password, &cfg.Password},
		{"endpoint", envEndpoint, m.Endpoint, &cfg.Endpoint},
	}

	for _, s := range settings {
		if s.value.IsUnknown() {
			diags.AddAttributeError(path.Root(s.attr), "Unknown provider setting",
				fmt.Sprintf("%q must be known when the provider is configured: set it statically or via %s.", s.attr, s.env))
			continue
		}
		if !s.value.IsNull() {
			*s.dst = s.value.ValueString()
		} else if v := getenv(s.env); v != "" {
			*s.dst = v
		}
		if *s.dst == "" {
			diags.AddAttributeError(path.Root(s.attr), "Missing provider setting",
				fmt.Sprintf("Set %q in the provider block or the %s environment variable.", s.attr, s.env))
		}
	}

	if !diags.HasError() && !isHTTPURL(cfg.Endpoint) {
		diags.AddAttributeError(path.Root("endpoint"), "Invalid provider setting",
			fmt.Sprintf("endpoint %q is not an absolute http(s) URL.", cfg.Endpoint))
	}

	return cfg, diags
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}
