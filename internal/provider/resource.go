// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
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

// importNumber parses the ID of an import that is a number; what names the number in the error.
func importNumber(id, what string, diags *diag.Diagnostics) (int64, bool) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n < 1 {
		diags.AddError("Invalid import ID", fmt.Sprintf("%q is not %s.", id, what))
		return 0, false
	}
	return n, true
}
