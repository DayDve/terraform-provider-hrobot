// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

// Package api embeds the OpenAPI description of the Robot webservice endpoints
// the provider uses and validates HTTP traffic against it: in front of the fake and
// in front of the real API in acceptance tests.
package api

import (
	"context"
	_ "embed" // the spec is embedded below
	"fmt"

	"github.com/getkin/kin-openapi/openapi3"
)

//go:embed openapi.yaml
var spec []byte

// Load parses and validates the spec.
func Load(ctx context.Context) (*openapi3.T, error) {
	doc, err := openapi3.NewLoader().LoadFromData(spec)
	if err != nil {
		return nil, fmt.Errorf("loading the Robot API spec: %w", err)
	}
	if err := doc.Validate(ctx); err != nil {
		return nil, fmt.Errorf("validating the Robot API spec: %w", err)
	}
	return doc, nil
}
