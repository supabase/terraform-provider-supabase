package provider

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/echoprovider"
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

func TestResolveEndpoint(t *testing.T) {
	const (
		configURL = "https://api.cfg.example"
		envURL    = "https://api.env.example"
		invalid   = "Invalid Supabase API Endpoint"
	)

	tests := map[string]struct {
		config    types.String
		env       string
		want      string
		wantError string
	}{
		"default":               {config: types.StringNull(), want: "https://api.supabase.com"},
		"env only":              {config: types.StringNull(), env: envURL, want: envURL},
		"config only":           {config: types.StringValue(configURL), want: configURL},
		"config wins":           {config: types.StringValue(configURL), env: envURL, want: configURL},
		"empty config":          {config: types.StringValue(""), env: envURL, want: "https://api.supabase.com"},
		"trimmed config":        {config: types.StringValue("  https://x.example  "), want: "https://x.example"},
		"trimmed env":           {config: types.StringNull(), env: "  https://x.example  ", want: "https://x.example"},
		"http with port":        {config: types.StringValue("http://127.0.0.1:54321"), want: "http://127.0.0.1:54321"},
		"whitespace only":       {config: types.StringValue("   "), wantError: invalid},
		"missing scheme":        {config: types.StringValue("api.supabase.com"), wantError: invalid},
		"malformed":             {config: types.StringValue("http:////api.supabase.com"), wantError: invalid},
		"unsupported scheme":    {config: types.StringValue("ftp://api.supabase.com"), wantError: invalid},
		"port without hostname": {config: types.StringValue("https://:443"), wantError: invalid},
		"port out of range":     {config: types.StringValue("https://localhost:99999"), wantError: invalid},
		"empty port":            {config: types.StringValue("https://selfhosted.example.com:"), wantError: invalid},
		"query":                 {config: types.StringValue("https://gateway.example/supabase?tenant=x"), wantError: invalid},
		"empty query":           {config: types.StringValue("https://gateway.example/supabase?"), wantError: invalid},
		"fragment":              {config: types.StringValue("https://gateway.example/supabase#frag"), wantError: invalid},
		"empty fragment":        {config: types.StringValue("https://gateway.example/supabase#"), wantError: invalid},
		"invalid env":           {config: types.StringNull(), env: "api.supabase.com", wantError: invalid},
		"unknown config":        {config: types.StringUnknown(), env: envURL, wantError: "Unknown Supabase API Endpoint"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("SUPABASE_API_ENDPOINT", tt.env)

			got, diags := resolveEndpoint(tt.config)
			assertAttributeErrors(t, diags, path.Root("endpoint"), tt.wantError)
			if tt.wantError == "" && got != tt.want {
				t.Errorf("resolveEndpoint() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveAccessToken(t *testing.T) {
	const missing = "Missing Supabase API Access Token"

	tests := map[string]struct {
		config     types.String
		env        string
		want       string
		wantErrors []string
	}{
		"env only":        {config: types.StringNull(), env: "env-token", want: "env-token"},
		"config only":     {config: types.StringValue("config-token"), want: "config-token"},
		"config wins":     {config: types.StringValue("config-token"), env: "env-token", want: "config-token"},
		"trimmed config":  {config: types.StringValue("  config-token\n"), want: "config-token"},
		"trimmed env":     {config: types.StringNull(), env: "  env-token\n", want: "env-token"},
		"missing":         {config: types.StringNull(), wantErrors: []string{missing}},
		"empty config":    {config: types.StringValue(""), env: "env-token", wantErrors: []string{missing}},
		"whitespace only": {config: types.StringNull(), env: "   ", wantErrors: []string{missing}},
		"unknown config":  {config: types.StringUnknown(), env: "env-token", wantErrors: []string{"Unknown Supabase API Access Token"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("SUPABASE_ACCESS_TOKEN", tt.env)

			got, diags := resolveAccessToken(tt.config)
			assertAttributeErrors(t, diags, path.Root("access_token"), tt.wantErrors...)
			if len(tt.wantErrors) == 0 && got != tt.want {
				t.Errorf("resolveAccessToken() = %q, want %q", got, tt.want)
			}
		})
	}
}

// assertAttributeErrors checks that diags holds exactly the errors with the given
// summaries, in order, all on the attribute at want. An empty summary is ignored.
func assertAttributeErrors(t *testing.T, diags diag.Diagnostics, want path.Path, summaries ...string) {
	t.Helper()

	var got []string
	for _, d := range diags {
		got = append(got, d.Summary())
		withPath, ok := d.(diag.DiagnosticWithPath)
		if !ok || !withPath.Path().Equal(want) || d.Severity() != diag.SeverityError {
			t.Errorf("diagnostic %q is not an error on %s", d.Summary(), want)
		}
	}
	summaries = slices.DeleteFunc(slices.Clone(summaries), func(s string) bool { return s == "" })
	if !slices.Equal(got, summaries) {
		t.Errorf("error summaries = %q, want %q", got, summaries)
	}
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
