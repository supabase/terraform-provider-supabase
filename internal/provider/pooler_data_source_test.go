package provider

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAccPoolerDataSource(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	t.Parallel()
	dataSourceName := "data.supabase_pooler.test"
	projectRef := testAccSharedProject(t, organizationID)

	// The test called t.Parallel() itself, before creating the shared project: see testAccSharedProject.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Read testing
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Pooler/basic/"),
				ConfigVariables: config.Variables{
					"project_ref": config.StringVariable(projectRef),
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("project_ref"), knownvalue.StringExact(projectRef)),
					statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("url"), knownvalue.MapPartial(map[string]knownvalue.Check{
						"transaction": knownvalue.NotNull(),
					})),
				},
			},
		},
	})
}
