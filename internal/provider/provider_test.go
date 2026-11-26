package provider

import (
	"crypto/ed25519"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"golang.org/x/crypto/ssh"

	"github.com/DayDve/terraform-provider-hrobot/internal/fake"
)

// testAcc runs the acceptance test built by newCase against a fake Robot API.
// newCase gets the provider block to prepend to the configuration of every step.
func testAcc(t *testing.T, newCase func(provider string) resource.TestCase) {
	t.Parallel()
	tc := newCase(fmt.Sprintf(`
provider "hrobot" {
  endpoint = %q
  username = %q
  password = %q
}
`, fake.Start(t), fake.Username, fake.Password))
	tc.ProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
		"hrobot": providerserver.NewProtocol6WithError(New("test")()),
	}
	resource.UnitTest(t, tc)
}

// testName returns a unique name for objects created by a test, easy to find if left over.
func testName() string {
	return acctest.RandomWithPrefix("tf-acc")
}

// testPublicKey returns a new public key with the given comment and its fingerprint.
func testPublicKey(t *testing.T, comment string) (key, fingerprint string) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return authorizedKey(sshPub) + " " + comment + "\n", ssh.FingerprintLegacyMD5(sshPub)
}
