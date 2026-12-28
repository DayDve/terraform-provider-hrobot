// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"golang.org/x/crypto/ssh"
)

// parsePublicKey parses a single public key in OpenSSH format, as in a .pub file.
func parsePublicKey(s string) (ssh.PublicKey, error) {
	pub, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(s))
	switch {
	case err != nil:
		return nil, fmt.Errorf("not a public key in OpenSSH format: %w", err)
	case len(options) > 0:
		return nil, errors.New("authorized_keys options are not allowed")
	case strings.TrimSpace(string(rest)) != "":
		return nil, errors.New("only one key is allowed")
	}
	return pub, nil
}

// authorizedKey formats a key as "<type> <base64>", without a comment.
func authorizedKey(pub ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
}

// sameKey reports whether a and b hold the same key, whatever their comments and whitespace.
func sameKey(a, b string) bool {
	ka, errA := parsePublicKey(a)
	kb, errB := parsePublicKey(b)
	return errA == nil && errB == nil && authorizedKey(ka) == authorizedKey(kb)
}

// publicKeyValidator accepts what parsePublicKey accepts.
type publicKeyValidator struct{}

func (publicKeyValidator) Description(context.Context) string {
	return "must be a single public key in OpenSSH format"
}

func (v publicKeyValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (publicKeyValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := parsePublicKey(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid public key", err.Error())
	}
}
