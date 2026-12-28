// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
)

// addressValidator accepts the addresses valid accepts; description says which.
type addressValidator struct {
	description string
	valid       func(string) bool
}

func (v addressValidator) Description(context.Context) string { return v.description }

func (v addressValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v addressValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if !req.ConfigValue.IsNull() && !req.ConfigValue.IsUnknown() && !v.valid(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid address", "The value "+v.description+".")
	}
}
