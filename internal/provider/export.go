package provider

import (
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/provider"
)

// DefaultAPIEndpoint is the Management API endpoint used when none is configured.
// It is exported so acceptance tests in other packages can mock it.
const DefaultAPIEndpoint = defaultApiEndpoint

// NewWithBaseClient returns a provider that sends requests through base. Tests
// use it to route requests through the HTTP client that gock intercepts.
func NewWithBaseClient(version string, base *http.Client) func() provider.Provider {
	return func() provider.Provider {
		return &SupabaseProvider{version: version, baseHTTPClient: base}
	}
}
