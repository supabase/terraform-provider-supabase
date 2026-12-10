package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/examples"
	"github.com/supabase/terraform-provider-supabase/internal/acctest"
)

// Plans and applies the embedded documentation example against a stand-in API,
// because a data source reads the API at plan time. The handler fails the test on
// any request other than the one the data source should make.
func TestAccNetworkBansDataSource_example(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != networkBansApiPath {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		if err := json.NewEncoder(w).Encode(api.NetworkBanResponse{
			BannedIpv4Addresses: []string{"1.2.3.4", "5.6.7.8"},
		}); err != nil {
			t.Errorf("encoding reply: %v", err)
		}
	}))
	t.Cleanup(server.Close)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config: providerConfigForEndpoint(server.URL) + examples.NetworkBansDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.supabase_network_bans.current", "project_ref", testProjectRef),
					resource.TestCheckResourceAttr("data.supabase_network_bans.current", "banned_ipv4_addresses.#", "2"),
					resource.TestCheckTypeSetElemAttr("data.supabase_network_bans.current", "banned_ipv4_addresses.*", "1.2.3.4"),
					resource.TestCheckTypeSetElemAttr("data.supabase_network_bans.current", "banned_ipv4_addresses.*", "5.6.7.8"),
				),
			},
		},
	})
}

func TestAccNetworkBansDataSource_empty(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	projectResourceName := "supabase_project.test"
	dataSourceName := "data.supabase_network_bans.test"

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// A newly created project has no banned addresses
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/NetworkBans/basic/"),
				ConfigVariables: config.Variables{
					"organization_id": config.StringVariable(organizationID),
					"project_name":    config.StringVariable(acctest.RandomName()),
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.CompareValuePairs(
						dataSourceName, tfjsonpath.New("project_ref"),
						projectResourceName, tfjsonpath.New("id"),
						compare.ValuesSame(),
					),
					statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("banned_ipv4_addresses"), knownvalue.SetSizeExact(0)),
				},
			},
		},
	})
}
