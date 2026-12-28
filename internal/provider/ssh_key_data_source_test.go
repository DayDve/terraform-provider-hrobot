// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// Data sources depend on the key resource so that they are read after it is created.
const sshKeyDataSourcesConfig = `
data "hrobot_ssh_key" "by_name" {
  name       = hrobot_ssh_key.test.name
  depends_on = [hrobot_ssh_key.test]
}

data "hrobot_ssh_key" "by_fingerprint" {
  fingerprint = hrobot_ssh_key.test.fingerprint
  depends_on  = [hrobot_ssh_key.test]
}

data "hrobot_ssh_keys" "all" {
  depends_on = [hrobot_ssh_key.test]
}
`

func TestAccSSHKeyDataSources(t *testing.T) {
	testAcc(t, func(t *testing.T, provider string) resource.TestCase {
		name := testName()
		key, fingerprint := testPublicKey(t, "me@host")
		want := map[string]knownvalue.Check{
			"name":        knownvalue.StringExact(name),
			"fingerprint": knownvalue.StringExact(fingerprint),
			"public_key":  knownvalue.StringExact(strings.TrimSuffix(key, " me@host\n")),
		}
		return resource.TestCase{Steps: []resource.TestStep{{
			Config: provider + sshKeyConfig("test", name, key) + sshKeyDataSourcesConfig,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("data.hrobot_ssh_key.by_name", tfjsonpath.Path{}, knownvalue.ObjectExact(want)),
				statecheck.ExpectKnownValue("data.hrobot_ssh_key.by_fingerprint", tfjsonpath.Path{}, knownvalue.ObjectExact(want)),
			},
			// Other keys may exist in a real account.
			Check: resource.TestCheckTypeSetElemNestedAttrs("data.hrobot_ssh_keys.all", "keys.*", map[string]string{
				"name":        name,
				"fingerprint": fingerprint,
			}),
		}}}
	})
}

func TestAccSSHKeyDataSourceAmbiguousName(t *testing.T) {
	testAcc(t, func(t *testing.T, provider string) resource.TestCase {
		name := testName()
		key, _ := testPublicKey(t, "")
		otherKey, _ := testPublicKey(t, "")
		return resource.TestCase{Steps: []resource.TestStep{{
			Config: provider + sshKeyConfig("test", name, key) + sshKeyConfig("other", name, otherKey) + `
data "hrobot_ssh_key" "by_name" {
  name       = hrobot_ssh_key.test.name
  depends_on = [hrobot_ssh_key.test, hrobot_ssh_key.other]
}
`,
			ExpectError: regexp.MustCompile(`2 SSH keys are named`),
		}}}
	})
}
