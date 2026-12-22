package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/echoprovider"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"gopkg.in/h2non/gock.v1"
)

// newWithBaseClient injects a base HTTP client into the provider for acceptance
// tests that rely on gock to intercept requests through the retrying transport.
func newWithBaseClient(version string, base *http.Client) func() provider.Provider {
	return func() provider.Provider {
		return &SupabaseProvider{version: version, baseHTTPClient: base}
	}
}

// testAccProtoV6ProviderFactories are used to instantiate a provider during
// acceptance testing. The factory function will be invoked for every Terraform
// CLI command executed to create a provider server to which the CLI can
// reattach.
var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"supabase": providerserver.NewProtocol6WithError(newWithBaseClient("test", http.DefaultClient)()),
}

var testAccProtoV6ProviderFactoriesActual = map[string]func() (tfprotov6.ProviderServer, error){
	"supabase": providerserver.NewProtocol6WithError(New("test")()),
}

// testAccProtoV6ProviderFactoriesWithEcho adds the echo provider, which copies ephemeral values into state so tests
// can check them.
var testAccProtoV6ProviderFactoriesWithEcho = map[string]func() (tfprotov6.ProviderServer, error){
	"supabase": providerserver.NewProtocol6WithError(New("test")()),
	"echo":     echoprovider.NewProviderServer(),
}

// offlineProviderConfig configures the provider in HCL instead of environment
// variables, so tests that never reach the API can use resource.ParallelTest.
// testAccPreCheck sets environment variables, which Go forbids in parallel tests.
// The endpoint is a closed local port, so an accidental API call fails at once
// and never reaches a real Supabase API with the fake token.
const offlineProviderConfig = `
provider "supabase" {
  access_token = "test"
  endpoint     = "http://127.0.0.1:1"
}
`

// providerConfigForEndpoint configures the provider in HCL to talk to a stand-in
// API, such as an httptest server, so a test can plan data sources that read the
// API at plan time and still use resource.ParallelTest.
func providerConfigForEndpoint(endpoint string) string {
	return fmt.Sprintf(`
provider "supabase" {
  access_token = "test"
  endpoint     = %q
}
`, endpoint)
}

func testAccPreCheck(t *testing.T) {
	// You can add code here to run prior to any test case execution, for example assertions
	// about the appropriate environment variables being set are common to see in a pre-check
	// function.

	// We override the env vars to make sure tests pass

	// Setting an access token is required now because it is validated in the
	// Configure function in provider.go
	t.Setenv("SUPABASE_ACCESS_TOKEN", "test")

	// Setting the API endpoint to a value used in the tests so that mocks
	// can verify the correct endpoint calls
	t.Setenv("SUPABASE_API_ENDPOINT", defaultApiEndpoint)
}

func TestAccProviderConfigure_AccessTokenRequired(t *testing.T) {
	// Verify that an error is returned when neither the
	// access_token configuration nor the
	// SUPABASE_ACCESS_TOKEN environment variable is set.
	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Setenv("SUPABASE_ACCESS_TOKEN", "")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
				ExpectError: regexp.MustCompile("Missing Supabase API Access Token"),
			},
		},
	})
}

func TestAccProviderConfigure_EnvVarOnly(t *testing.T) {
	// Verify that setting only the SUPABASE_ACCESS_TOKEN
	// environment variable successfully configures the provider.
	defer gock.OffAll()
	gock.New(defaultApiEndpoint).
		Get(branchesApiPath).
		MatchHeader("Authorization", "^Bearer env-token$").
		Persist().
		Reply(http.StatusOK).
		JSON([]map[string]any{})

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Setenv("SUPABASE_ACCESS_TOKEN", "env-token")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
			},
		},
	})
}

func TestAccProviderConfigure_ConfigOnly(t *testing.T) {
	// Verify that setting only the access_token
	// in the provider configuration successfully configures the provider.
	defer gock.OffAll()
	gock.New(defaultApiEndpoint).
		Get(branchesApiPath).
		MatchHeader("Authorization", "^Bearer config-token$").
		Persist().
		Reply(http.StatusOK).
		JSON([]map[string]any{})

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Setenv("SUPABASE_ACCESS_TOKEN", "")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "supabase" {
  access_token = "config-token"
}

data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
			},
		},
	})
}

func TestAccProviderConfigure_ConfigTakesPrecedence(t *testing.T) {
	// Verify that when both the access_token configuration and
	// SUPABASE_ACCESS_TOKEN environment variable
	// are set, the configuration value takes precedence.
	defer gock.OffAll()
	gock.New(defaultApiEndpoint).
		Get(branchesApiPath).
		MatchHeader("Authorization", "^Bearer config-token$").
		Persist().
		Reply(http.StatusOK).
		JSON([]map[string]any{})

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Setenv("SUPABASE_ACCESS_TOKEN", "env-token")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "supabase" {
  access_token = "config-token"
}

data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
			},
		},
	})
}

func TestAccProviderConfigure_EndpointDefault(t *testing.T) {
	// Verify that when neither the endpoint configuration nor the
	// SUPABASE_API_ENDPOINT environment variable is set,
	// the endpoint defaults to defaultApiEndpoint.

	defer gock.OffAll()
	gock.New(defaultApiEndpoint).
		Get(branchesApiPath).
		Persist().
		Reply(http.StatusOK).
		JSON([]map[string]any{})

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Setenv("SUPABASE_API_ENDPOINT", "")
			t.Setenv("SUPABASE_ACCESS_TOKEN", "test-token")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
			},
		},
	})
}

func TestAccProviderConfigure_EndpointEnvVarOnly(t *testing.T) {
	// Verify that setting only the SUPABASE_API_ENDPOINT environment variable
	// successfully configures the provider.
	defer gock.OffAll()
	gock.New("https://api.env-endpoint.com").
		Get(branchesApiPath).
		Persist().
		Reply(http.StatusOK).
		JSON([]map[string]any{})

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Setenv("SUPABASE_API_ENDPOINT", "https://api.env-endpoint.com")
			t.Setenv("SUPABASE_ACCESS_TOKEN", "test-token")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
			},
		},
	})
}

func TestAccProviderConfigure_EndpointConfigOnly(t *testing.T) {
	// Verify that setting only the endpoint in the provider
	// configuration successfully configures the provider.
	defer gock.OffAll()
	gock.New("https://api.config-endpoint.com").
		Get(branchesApiPath).
		Persist().
		Reply(http.StatusOK).
		JSON([]map[string]any{})

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Setenv("SUPABASE_API_ENDPOINT", "")
			t.Setenv("SUPABASE_ACCESS_TOKEN", "test-token")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "supabase" {
  endpoint = "https://api.config-endpoint.com"
}

data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
			},
		},
	})
}

func TestAccProviderConfigure_EndpointConfigTakesPrecedence(t *testing.T) {
	// Verify that when both the endpoint configuration and SUPABASE_API_ENDPOINT
	// environment variable are set, the configuration value takes precedence.
	defer gock.OffAll()
	gock.New("https://api.config-endpoint.com").
		Get(branchesApiPath).
		Persist().
		Reply(http.StatusOK).
		JSON([]map[string]any{})

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Setenv("SUPABASE_API_ENDPOINT", "https://api.env-endpoint.com")
			t.Setenv("SUPABASE_ACCESS_TOKEN", "test-token")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "supabase" {
  endpoint = "https://api.config-endpoint.com"
}

data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
			},
		},
	})
}

func TestAccProviderTrimsAccessTokenWhitespace(t *testing.T) {
	// Verify that access tokens with trailing whitespace (common from file() function)
	// are trimmed before being set in the Authorization header.
	defer gock.OffAll()
	gock.New(defaultApiEndpoint).
		Get(branchesApiPath).
		MatchHeader("Authorization", "^Bearer sbp_test123$").
		Persist().
		Reply(http.StatusOK).
		JSON([]map[string]any{})

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
provider "supabase" {
  access_token = "sbp_test123\n"
}

data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
			},
		},
	})
}

func TestAccProviderConfigure_EndpointValidation_Invalid(t *testing.T) {
	// Verify that invalid endpoints trigger a diagnostic error and halt execution.
	invalidEndpoints := []string{
		"api.supabase.com",                          // Missing scheme
		"http:////api.supabase.com",                 // Malformed
		"ftp://api.supabase.com",                    // Unsupported scheme
		"https://:443",                              // Port without hostname
		"https://localhost:99999",                   // Port out of range
		"https://gateway.example/supabase?tenant=x", // Query component
		"https://gateway.example/supabase?",         // Empty query component
		"https://gateway.example/supabase#frag",     // Fragment component
		"https://gateway.example/supabase#",         // Empty fragment
		"https://selfhosted.example.com:",           // Empty explicit port
		"   ",                                       // Whitespace-only endpoint
	}

	for _, endpoint := range invalidEndpoints {
		t.Run(endpoint, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
					t.Setenv("SUPABASE_API_ENDPOINT", endpoint)
					t.Setenv("SUPABASE_ACCESS_TOKEN", "test-token")
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: fmt.Sprintf(`
data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
						ExpectError: regexp.MustCompile("Invalid Supabase API Endpoint"),
					},
				},
			})
		})
	}
}

func TestAccProviderConfigure_EndpointValidation_Trimmed(t *testing.T) {
	// Verify that endpoints with accidental whitespace are successfully trimmed and used.
	defer gock.OffAll()
	gock.New("https://api.supabase.com").
		Get(branchesApiPath).
		Persist().
		Reply(http.StatusOK).
		JSON([]map[string]any{})

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			t.Setenv("SUPABASE_API_ENDPOINT", "  https://api.supabase.com  ")
			t.Setenv("SUPABASE_ACCESS_TOKEN", "test-token")
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "supabase_branch" "test" {
  parent_project_ref = "%s"
}
`, testProjectRef),
			},
		},
	})
}

type fakeRegistry struct{}

func (fakeRegistry) Resources() []func() fwresource.Resource {
	return []func() fwresource.Resource{NewProjectResource}
}

func (fakeRegistry) DataSources() []func() datasource.DataSource {
	return []func() datasource.DataSource{NewPoolerDataSource}
}

func (fakeRegistry) EphemeralResources() []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{NewBranchEphemeralResource}
}

func (fakeRegistry) Functions() []func() function.Function {
	return []func() function.Function{NewBuildConnectionURLFunction}
}

func TestProviderUsesInjectedRegistry(t *testing.T) {
	p := &SupabaseProvider{registry: fakeRegistry{}}
	if got := len(p.Resources(context.Background())); got != 1 {
		t.Errorf("expected 1 resource, got %d", got)
	}
	if got := len(p.DataSources(context.Background())); got != 1 {
		t.Errorf("expected 1 data source, got %d", got)
	}
	if got := len(p.EphemeralResources(context.Background())); got != 1 {
		t.Errorf("expected 1 ephemeral resource, got %d", got)
	}
	if got := len(p.Functions(context.Background())); got != 1 {
		t.Errorf("expected 1 function, got %d", got)
	}

	def := &SupabaseProvider{}
	if got := len(def.Resources(context.Background())); got != len(generatedRegistry{}.Resources()) {
		t.Errorf("nil registry should default to the generated one, got %d resources", got)
	}
}
