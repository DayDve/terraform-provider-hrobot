package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

// resourceData gives an embedding resource what the provider configured.
type resourceData struct {
	client *client.Client
	// getenv reads the safety switches.
	getenv func(string) string
}

func (r *resourceData) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if d, ok := req.ProviderData.(*resourceData); ok { // nil until the provider is configured
		*r = *d
	}
}
