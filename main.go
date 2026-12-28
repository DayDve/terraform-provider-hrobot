// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

// Command terraform-provider-hrobot is the Terraform provider for the Hetzner Robot webservice.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/DayDve/terraform-provider-hrobot/internal/provider"
)

// version is set at release build time via -ldflags.
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers like delve")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/daydve/hrobot",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
