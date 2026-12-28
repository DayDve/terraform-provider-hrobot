// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

// dataSourceClient gives an embedding data source the client configured by the provider.
type dataSourceClient struct {
	client *client.Client
}

func (d *dataSourceClient) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	d.client, _ = req.ProviderData.(*client.Client) // nil until the provider is configured
}

// lookup describes what a data source looks up by name, for its errors: kind and kinds, its
// plural, name it, by is the attribute that identifies one.
type lookup struct {
	kind, kinds, by string
}

// findNamed returns the only item with the given name: Robot does not keep names unique.
// describe returns the name and the identifier of an item.
func findNamed[T any](l lookup, items []T, name string, describe func(*T) (name, id string)) (T, error) {
	var found []string // identifiers
	var item T
	for i := range items {
		if n, id := describe(&items[i]); n == name {
			found = append(found, id)
			item = items[i]
		}
	}
	switch len(found) {
	case 0:
		return item, fmt.Errorf("no %s is named %q", l.kind, name)
	case 1:
		return item, nil
	default:
		return item, fmt.Errorf("%d %s are named %q (%s): look the %s up by its %s",
			len(found), l.kinds, name, strings.Join(found, ", "), l.kind, l.by)
	}
}

// Computed attributes make up most data source schemas.

func computedString(description string) schema.StringAttribute {
	return schema.StringAttribute{MarkdownDescription: description, Computed: true}
}

func computedStrings(description string) schema.ListAttribute {
	return schema.ListAttribute{MarkdownDescription: description, ElementType: types.StringType, Computed: true}
}

func computedInt64(description string) schema.Int64Attribute {
	return schema.Int64Attribute{MarkdownDescription: description, Computed: true}
}
