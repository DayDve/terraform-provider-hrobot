// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/DayDve/terraform-provider-hrobot/internal/client"
)

func TestResolveConfig(t *testing.T) {
	str := types.StringValue
	null := types.StringNull()

	tests := []struct {
		name    string
		model   providerModel
		env     map[string]string
		want    client.Config
		wantErr bool
	}{
		{
			name:  "attributes only, default endpoint",
			model: providerModel{Username: str("u"), Password: str("p"), Endpoint: null},
			want:  client.Config{Username: "u", Password: "p", Endpoint: defaultEndpoint},
		},
		{
			name:  "environment only",
			model: providerModel{Username: null, Password: null, Endpoint: null},
			env:   map[string]string{envUsername: "eu", envPassword: "ep", envEndpoint: "http://127.0.0.1:8080"},
			want:  client.Config{Username: "eu", Password: "ep", Endpoint: "http://127.0.0.1:8080"},
		},
		{
			name:  "attributes win over environment",
			model: providerModel{Username: str("u"), Password: str("p"), Endpoint: str("https://example.test")},
			env:   map[string]string{envUsername: "eu", envPassword: "ep", envEndpoint: "http://127.0.0.1:8080"},
			want:  client.Config{Username: "u", Password: "p", Endpoint: "https://example.test"},
		},
		{
			name:    "explicit empty attribute is not replaced by environment",
			model:   providerModel{Username: str(""), Password: str("p"), Endpoint: null},
			env:     map[string]string{envUsername: "eu"},
			wantErr: true,
		},
		{
			name:    "missing username",
			model:   providerModel{Username: null, Password: str("p"), Endpoint: null},
			wantErr: true,
		},
		{
			name:    "missing password",
			model:   providerModel{Username: str("u"), Password: null, Endpoint: null},
			wantErr: true,
		},
		{
			name:    "unknown value",
			model:   providerModel{Username: types.StringUnknown(), Password: str("p"), Endpoint: null},
			wantErr: true,
		},
		{
			name:    "relative endpoint",
			model:   providerModel{Username: str("u"), Password: str("p"), Endpoint: str("robot-ws.your-server.de")},
			wantErr: true,
		},
		{
			name:    "non-http endpoint",
			model:   providerModel{Username: str("u"), Password: str("p"), Endpoint: str("ftp://example.test")},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, diags := resolveConfig(tt.model, func(k string) string { return tt.env[k] })
			if diags.HasError() != tt.wantErr {
				t.Fatalf("errors = %v, wantErr %v", diags, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("config = %+v, want %+v", got, tt.want)
			}
		})
	}
}
