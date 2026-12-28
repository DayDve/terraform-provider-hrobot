// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func sshKeyConfig(label, name, key string) string {
	return fmt.Sprintf(`
resource "hrobot_ssh_key" %q {
  name       = %q
  public_key = %q
}
`, label, name, key)
}

func TestAccSSHKey(t *testing.T) {
	testAcc(t, func(t *testing.T, provider string) resource.TestCase {
		const addr = "hrobot_ssh_key.test"
		name := testName()
		key, fingerprint := testPublicKey(t, "me@host")
		otherKey, otherFingerprint := testPublicKey(t, "me@host")
		hasFingerprint := func(fp string) statecheck.StateCheck {
			return statecheck.ExpectKnownValue(addr, tfjsonpath.New("fingerprint"), knownvalue.StringExact(fp))
		}

		return resource.TestCase{Steps: []resource.TestStep{
			{
				Config: provider + sshKeyConfig("test", name, key),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectKnownValue(addr, tfjsonpath.New("fingerprint"), knownvalue.StringExact(fingerprint)),
				}},
				ConfigStateChecks: []statecheck.StateCheck{hasFingerprint(fingerprint)},
			},
			{
				// A new comment is not a new key: only the rename is applied.
				Config: provider + sshKeyConfig("test", name+"-renamed", strings.Replace(key, "me@host", "you@host", 1)),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(addr, tfjsonpath.New("name"), knownvalue.StringExact(name+"-renamed")),
				},
			},
			{
				// Robot keeps no comment, the configuration has one: the import plans no changes.
				Config:          provider + sshKeyConfig("test", name+"-renamed", key),
				ResourceName:    addr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportStateId:   fingerprint,
			},
			{
				Config: provider + sshKeyConfig("test", name+"-renamed", otherKey),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{hasFingerprint(otherFingerprint)},
			},
		}}
	})
}

func TestAccSSHKeyUnknownAtPlan(t *testing.T) {
	testAcc(t, func(t *testing.T, provider string) resource.TestCase {
		const addr = "hrobot_ssh_key.test"
		key, fingerprint := testPublicKey(t, "")
		return resource.TestCase{Steps: []resource.TestStep{{
			Config: provider + fmt.Sprintf(`
resource "terraform_data" "key" {
  input = %q
}

resource "hrobot_ssh_key" "test" {
  name       = %q
  public_key = terraform_data.key.output
}
`, key, testName()),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectUnknownValue(addr, tfjsonpath.New("fingerprint")),
			}},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(addr, tfjsonpath.New("fingerprint"), knownvalue.StringExact(fingerprint)),
			},
		}}}
	})
}

func TestAccSSHKeyAlreadyExists(t *testing.T) {
	testAcc(t, func(t *testing.T, provider string) resource.TestCase {
		name := testName()
		key, _ := testPublicKey(t, "")
		first := provider + sshKeyConfig("first", name, key)
		return resource.TestCase{Steps: []resource.TestStep{
			{Config: first},
			{
				Config:      first + sshKeyConfig("second", name, key),
				ExpectError: regexp.MustCompile(`Import it instead`),
			},
		}}
	})
}
