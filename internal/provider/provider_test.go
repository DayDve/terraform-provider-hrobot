// Copyright (c) 2026 Vitaliy Elin
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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
		skipUnlessRobot(t, writes)
		testAccRobot(t, newCase)
	})
}

// testAccRobot runs the acceptance test against the real API through the validating proxy.
func testAccRobot(t *testing.T, newCase func(t *testing.T, provider string) resource.TestCase) {
	t.Parallel()
	// Credentials come from the environment, the provider block only routes through the proxy.
	tc := newCase(t, fmt.Sprintf(`
provider "hrobot" {
  endpoint = %q
}
`, startProxy(t, robotEndpoint(t))))
	if tc.ProtoV6ProviderFactories == nil { // polls as in production: Robot limits requests
		tc.ProtoV6ProviderFactories = testProviders(os.Getenv, 0)
	}
	resource.Test(t, tc)
}

// skipUnlessRobot skips a test of the real API unless TF_ACC is set, and a test that
// writes when envReadOnly is set.
func skipUnlessRobot(t *testing.T, writes bool) {
	t.Helper()
	switch {
	case os.Getenv(resource.EnvTfAcc) == "":
		t.Skip("set TF_ACC=1 to run against the real Robot API")
	case writes && os.Getenv(envReadOnly) != "":
		t.Skip("the test writes, and " + envReadOnly + " is set")
	}
}

// robotClient returns a client of the real API behind the validating proxy.
func robotClient(t *testing.T) *client.Client {
	t.Helper()
	cfg, _ := resolveConfig(providerModel{}, os.Getenv) // checked by robotEndpoint
	cfg.Endpoint = startProxy(t, robotEndpoint(t))
	return client.New(cfg)
}

// orderableProducts returns the catalog of the real API, skipping the test when the account
// has ordering disabled, as production accounts usually do: Robot then answers 401 on the
// order endpoints.
func orderableProducts(t *testing.T, c *client.Client) []client.Product {
	t.Helper()
	products, err := c.Products(t.Context())
	var apiErr *client.Error
	switch {
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized:
		t.Skip(err)
	case err != nil:
		t.Fatal(err)
	}
	return products
}

// testAccFake runs the acceptance test against a fake only: for scenarios that need
// a prepared account, such as existing servers. Ordering and cancelling servers is allowed.
func testAccFake(t *testing.T, newCase func(t *testing.T, provider string) resource.TestCase, opts ...fake.Option) {
	t.Parallel()
	resource.UnitTest(t, withProvider(newCase(t, fakeProvider(fake.Start(t, opts...))), allowAll))
}

// fakeAccount starts a fake with opts and returns the provider block for it, and a client of
// it for steps that change the account outside Terraform.
func fakeAccount(t *testing.T, opts ...fake.Option) (provider string, robot *client.Client) {
	t.Helper()
	endpoint := fake.Start(t, opts...)
	return fakeProvider(endpoint), client.New(client.Config{
		Endpoint: endpoint, Username: fake.Username, Password: fake.Password, PollInterval: time.Millisecond,
	})
}

// testRobot runs a test of the client against the real API, as a subtest named robot:
// smoke runs only those (-run 'TestAcc/robot').
func testRobot(t *testing.T, writes bool, test func(t *testing.T, c *client.Client)) {
	t.Run("robot", func(t *testing.T) {
		skipUnlessRobot(t, writes)
		test(t, robotClient(t))
	})
}

// fakeProvider is the provider block for the fake at endpoint.
func fakeProvider(endpoint string) string {
	return fmt.Sprintf(`
provider "hrobot" {
  endpoint = %q
  username = %q
  password = %q
}
`, endpoint, fake.Username, fake.Password)
}

// allowAll is the environment with the safety switches on.
func allowAll(key string) string {
	if slices.Contains([]string{envAllowOrder, envAllowCancel, envAllowIPCancel, envAllowReinstall, envAllowReset}, key) {
		return "true"
	}
	return os.Getenv(key)
}

// withProvider adds a provider that reads the environment with getenv, unless the test
// case brings its own.
func withProvider(tc resource.TestCase, getenv func(string) string) resource.TestCase {
	if tc.ProtoV6ProviderFactories == nil {
		tc.ProtoV6ProviderFactories = testProviders(getenv, time.Millisecond)
	}
	return tc
}

// testProviders returns the provider, reading the environment with getenv and polling at
// the given interval (the default when zero).
func testProviders(getenv func(string) string, poll time.Duration) map[string]func() (tfprotov6.ProviderServer, error) {
	p := &hrobotProvider{version: "test", getenv: getenv, pollInterval: poll}
	return map[string]func() (tfprotov6.ProviderServer, error){
		"hrobot": providerserver.NewProtocol6WithError(p),
	}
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
	srv := httptest.NewServer(testOrdersOnly(t, validated))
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

// testOrdersOnly fails the test on an order that is not a test order and does not pass it on:
// a real one would buy a server.
func testOrdersOnly(t *testing.T, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/order/") {
			body, err := io.ReadAll(r.Body)
			form, parseErr := url.ParseQuery(string(body))
			if err != nil || parseErr != nil || form.Get("test") != "true" {
				t.Errorf("%s %s blocked: not a test order", r.Method, r.URL.Path)
				api.WriteError(w, http.StatusForbidden, "NOT_A_TEST_ORDER", "blocked by the test proxy")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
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
