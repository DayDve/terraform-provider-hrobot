package provider

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"golang.org/x/crypto/ssh"

	"github.com/DayDve/terraform-provider-hrobot/api"
	"github.com/DayDve/terraform-provider-hrobot/internal/client"
	"github.com/DayDve/terraform-provider-hrobot/internal/fake"
)

// envReadOnly limits real API runs to reading, e.g. on a production account: tests that
// write are skipped there, and the proxy rejects anything but GET.
const envReadOnly = "HROBOT_TEST_READONLY"

// testAcc runs the acceptance test built by newCase against a fake Robot API and,
// with TF_ACC set, against the real one: only for resources that are safe to create there.
// newCase gets the provider block to prepend to the configuration of every step.
func testAcc(t *testing.T, newCase func(t *testing.T, provider string) resource.TestCase) {
	testAccBoth(t, newCase, true)
}

// testAccReadOnly is testAcc for scenarios that only read, so they also run with envReadOnly.
func testAccReadOnly(t *testing.T, newCase func(t *testing.T, provider string) resource.TestCase) {
	testAccBoth(t, newCase, false)
}

func testAccBoth(t *testing.T, newCase func(t *testing.T, provider string) resource.TestCase, writes bool) {
	t.Parallel()
	t.Run("fake", func(t *testing.T) {
		testAccFake(t, newCase)
	})
	t.Run("robot", func(t *testing.T) {
		switch {
		case os.Getenv(resource.EnvTfAcc) == "":
			t.Skip("set TF_ACC=1 to run against the real Robot API")
		case writes && os.Getenv(envReadOnly) != "":
			t.Skip("the test writes, and " + envReadOnly + " is set")
		}
		t.Parallel()
		// Credentials come from the environment, the provider block only routes through the proxy.
		resource.Test(t, withProvider(newCase(t, fmt.Sprintf(`
provider "hrobot" {
  endpoint = %q
}
`, startProxy(t, robotEndpoint(t))))))
	})
}

// testAccFake runs the acceptance test against a fake only: for scenarios that need
// a prepared account, such as existing servers.
func testAccFake(t *testing.T, newCase func(t *testing.T, provider string) resource.TestCase, opts ...fake.Option) {
	t.Parallel()
	resource.UnitTest(t, withProvider(newCase(t, fmt.Sprintf(`
provider "hrobot" {
  endpoint = %q
  username = %q
  password = %q
}
`, fake.Start(t, opts...), fake.Username, fake.Password))))
}

func withProvider(tc resource.TestCase) resource.TestCase {
	tc.ProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
		"hrobot": providerserver.NewProtocol6WithError(New("test")()),
	}
	return tc
}

// robotCheck is the result of the one credentials check per test binary.
var robotCheck = sync.OnceValues(func() (string, error) {
	cfg, diags := resolveConfig(providerModel{}, os.Getenv)
	if diags.HasError() {
		return "", fmt.Errorf("%s: %s", diags.Errors()[0].Summary(), diags.Errors()[0].Detail())
	}
	if _, err := client.New(cfg).SSHKeys(context.Background()); err != nil {
		return "", err
	}
	return cfg.Endpoint, nil
})

// robotEndpoint returns the real API endpoint once the credentials are known to work.
// Every Terraform command of a test starts a new provider, and three failed logins block
// the IP: after a rejected check no test contacts the API.
func robotEndpoint(t *testing.T) string {
	t.Helper()
	endpoint, err := robotCheck()
	if err != nil {
		t.Fatalf("checking the Robot API credentials: %v", err)
	}
	return endpoint
}

// startProxy serves a proxy to target until the end of the test and returns its URL.
// Traffic that differs from the spec fails the test.
func startProxy(t *testing.T, target string) string {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(u)
		r.Out.Header.Del("Accept-Encoding") // the transport then decompresses for the validator
	}}
	validated, err := api.NewValidator(t.Context(), proxy, func(err error) { t.Errorf("Robot API: %v", err) })
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv(envReadOnly) != "" {
		validated = readOnly(t, validated)
	}
	srv := httptest.NewServer(validated)
	t.Cleanup(srv.Close)
	return srv.URL
}

// readOnly fails the test on any request but GET and does not pass it on.
func readOnly(t *testing.T, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("%s %s blocked: %s is set", r.Method, r.URL.Path, envReadOnly)
			api.WriteError(w, http.StatusForbidden, "READ_ONLY", "blocked by "+envReadOnly)
			return
		}
		next.ServeHTTP(w, r)
	})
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
