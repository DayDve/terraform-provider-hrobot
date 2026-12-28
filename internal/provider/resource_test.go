// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
)

func TestImportNumber(t *testing.T) {
	for id, want := range map[string]int64{"1": 1, "123456": 123456, "0": 0, "-1": 0, "x": 0, "": 0} {
		var diags diag.Diagnostics
		n, ok := importNumber(id, "a server number", &diags)
		if n != want || ok != (want > 0) || diags.HasError() == ok {
			t.Errorf("importNumber(%q) = %d, %v, %v", id, n, ok, diags)
		}
	}
}
