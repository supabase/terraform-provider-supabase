package provider

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/supabase/terraform-provider-supabase/examples"
	"github.com/supabase/terraform-provider-supabase/internal/acctest"
)

func TestAccPoolerDataSource(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	projectResourceName := "supabase_project.test"
	dataSourceName := "data.supabase_pooler.test"

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Read testing
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Pooler/basic/"),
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
					statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("url"), knownvalue.MapPartial(map[string]knownvalue.Check{
						"transaction": knownvalue.NotNull(),
					})),
				},
			},
		},
	})
}

// Plans the embedded documentation example against a stand-in API, because a
// data source reads the API at plan time.
func TestAccPoolerDataSource_example(t *testing.T) {
	server := newGuideServer(t, map[string]any{
		poolerApiPath: []map[string]any{
			{
				"database_type":     "PRIMARY",
				"pool_mode":         "transaction",
				"connection_string": "postgres://postgres.ref:[YOUR-PASSWORD]@aws-0-us-east-1.pooler.supabase.com:6543/postgres",
			},
			{
				"database_type":     "READ_REPLICA",
				"pool_mode":         "transaction",
				"connection_string": "postgres://postgres.ref:[YOUR-PASSWORD]@replica.pooler.supabase.com:6543/postgres",
			},
		},
	})

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config: providerConfigForEndpoint(server.URL) + examples.PoolerDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.supabase_pooler.production", "url.%", "1"),
					resource.TestCheckResourceAttr("data.supabase_pooler.production", "url.transaction", "postgres://postgres.ref:[YOUR-PASSWORD]@aws-0-us-east-1.pooler.supabase.com:6543/postgres"),
				),
			},
		},
	})
}
