// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package services_test

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/supabase/terraform-provider-supabase/internal/provider"
)

const defaultApiEndpoint = provider.DefaultAPIEndpoint

// testAccProtoV6ProviderFactories are used to instantiate a provider during
// acceptance testing. The factory function will be invoked for every Terraform
// CLI command executed to create a provider server to which the CLI can
// reattach.
var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"supabase": providerserver.NewProtocol6WithError(provider.NewWithBaseClient("test", http.DefaultClient)()),
}

var testAccProtoV6ProviderFactoriesActual = map[string]func() (tfprotov6.ProviderServer, error){
	"supabase": providerserver.NewProtocol6WithError(provider.New("test")()),
}

func testAccPreCheck(t *testing.T) {
	// We override the env vars to make sure tests pass.

	// Setting an access token is required now because it is validated in the
	// Configure function of the provider.
	t.Setenv("SUPABASE_ACCESS_TOKEN", "test")

	// Setting the API endpoint to a value used in the tests so that mocks
	// can verify the correct endpoint calls.
	t.Setenv("SUPABASE_API_ENDPOINT", defaultApiEndpoint)
}
