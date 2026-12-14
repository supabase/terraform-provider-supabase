package provider

import (
	"net/http"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/supabase/cli/pkg/api"
	"gopkg.in/h2non/gock.v1"

	"github.com/supabase/terraform-provider-supabase/examples"
)

func TestAccNetworkBansDataSource(t *testing.T) {
	defer gock.OffAll()
	gock.New(defaultApiEndpoint).
		Post(networkBansApiPath).
		Times(3).
		Reply(http.StatusCreated).
		JSON(api.NetworkBanResponse{
			BannedIpv4Addresses: []string{"1.2.3.4", "5.6.7.8"},
		})

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: examples.NetworkBansDataSourceConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.supabase_network_bans.test", "project_ref", testProjectRef),
					resource.TestCheckResourceAttr("data.supabase_network_bans.test", "banned_ipv4_addresses.#", "2"),
					resource.TestCheckTypeSetElemAttr("data.supabase_network_bans.test", "banned_ipv4_addresses.*", "1.2.3.4"),
					resource.TestCheckTypeSetElemAttr("data.supabase_network_bans.test", "banned_ipv4_addresses.*", "5.6.7.8"),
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

	t.Parallel()
	dataSourceName := "data.supabase_network_bans.test"
	projectRef := testAccSharedProject(t, organizationID)

	// The test called t.Parallel() itself, before creating the shared project: see testAccSharedProject.
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// The shared project has no banned addresses: no test bans any.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/NetworkBans/basic/"),
				ConfigVariables: config.Variables{
					"project_ref": config.StringVariable(projectRef),
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("project_ref"), knownvalue.StringExact(projectRef)),
					statecheck.ExpectKnownValue(dataSourceName, tfjsonpath.New("banned_ipv4_addresses"), knownvalue.SetSizeExact(0)),
				},
			},
		},
	})
}
