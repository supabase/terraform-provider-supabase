package provider

import (
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

// TestAccEdgeFunctionResource_upgradeFromV1_13_0 deploys a function with the last release that saved version 0 state,
// then checks that this provider reads that state without planning a change.
func TestAccEdgeFunctionResource_upgradeFromV1_13_0(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}
	t.Parallel()

	resourceName := "supabase_edge_function.test"
	projectRef := testAccSharedProject(t, organizationID)
	slug := testAccEdgeFunctionSlug()
	entrypoint := writeTestEntrypoint(t, `Deno.serve((req) => new Response("Hello"));`)
	// ExternalProviders can't be combined with ConfigDirectory, so the release's configuration is inline.
	released := fmt.Sprintf(`
resource "supabase_edge_function" "test" {
  project_ref = %q
  slug        = %q
  entrypoint  = %q
}
`, projectRef, slug, entrypoint)

	timestamp := knownvalue.StringRegexp(regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$`))
	// A redeployment would change the version, so both steps must see the same one.
	sameID := statecheck.CompareValue(compare.ValuesSame())
	sameVersion := statecheck.CompareValue(compare.ValuesSame())
	sameLocalChecksum := statecheck.CompareValue(compare.ValuesSame())

	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				// Keep this pin: later releases save version 1 state, which doesn't need the upgrade.
				ExternalProviders: map[string]resource.ExternalProvider{
					"supabase": {Source: "supabase/supabase", VersionConstraint: "1.13.0"},
				},
				Config: released,
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(resourceName, tfjsonpath.New("id")),
					sameVersion.AddStateValue(resourceName, tfjsonpath.New("version")),
					sameLocalChecksum.AddStateValue(resourceName, tfjsonpath.New("local_checksum")),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
				ConfigDirectory:          config.StaticDirectory("test-fixtures/EdgeFunction/basic/"),
				ConfigVariables:          testAccEdgeFunctionSharedVariables(projectRef, slug, entrypoint, nil, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(resourceName, tfjsonpath.New("id")),
					sameVersion.AddStateValue(resourceName, tfjsonpath.New("version")),
					sameLocalChecksum.AddStateValue(resourceName, tfjsonpath.New("local_checksum")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("created_at"), timestamp),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("updated_at"), timestamp),
				},
			},
		},
	})
}

// TestEdgeFunctionResource_UpgradeStateV0 sends saved version 0 state through the provider server, as Terraform does,
// so it covers the schema version, the prior schema and the upgrader together.
func TestEdgeFunctionResource_UpgradeStateV0(t *testing.T) {
	t.Parallel()

	str := func(v any) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	list := tftypes.List{ElementType: tftypes.String}

	for name, tc := range map[string]struct {
		state string
		want  map[string]tftypes.Value
	}{
		"every attribute set": {
			state: `{
				"project_ref": "abcdefghijklmnopqrst",
				"slug": "hello",
				"name": "Hello",
				"entrypoint": "functions/hello/index.ts",
				"import_map": "functions/hello/deno.json",
				"static_files": ["functions/hello/*.html", "functions/hello/*.json"],
				"verify_jwt": false,
				"id": "function-id",
				"version": 3,
				"status": "ACTIVE",
				"checksum": "remote-checksum",
				"local_checksum": "local-checksum",
				"created_at": 1767225600123,
				"updated_at": 1767323045999
			}`,
			want: map[string]tftypes.Value{
				"project_ref":    str("abcdefghijklmnopqrst"),
				"slug":           str("hello"),
				"name":           str("Hello"),
				"entrypoint":     str("functions/hello/index.ts"),
				"import_map":     str("functions/hello/deno.json"),
				"static_files":   tftypes.NewValue(list, []tftypes.Value{str("functions/hello/*.html"), str("functions/hello/*.json")}),
				"verify_jwt":     tftypes.NewValue(tftypes.Bool, false),
				"id":             str("function-id"),
				"version":        tftypes.NewValue(tftypes.Number, 3),
				"status":         str("ACTIVE"),
				"checksum":       str("remote-checksum"),
				"local_checksum": str("local-checksum"),
				"created_at":     str("2026-01-01T00:00:00Z"),
				"updated_at":     str("2026-01-02T03:04:05Z"),
			},
		},
		// Providers before verify_jwt was added also saved version 0 state, without that attribute.
		"null optional values and no verify_jwt": {
			state: `{
				"project_ref": "abcdefghijklmnopqrst",
				"slug": "hello",
				"name": "hello",
				"entrypoint": null,
				"import_map": null,
				"static_files": null,
				"id": "function-id",
				"version": 1,
				"status": "ACTIVE",
				"checksum": null,
				"local_checksum": null,
				"created_at": null,
				"updated_at": null
			}`,
			want: map[string]tftypes.Value{
				"project_ref":    str("abcdefghijklmnopqrst"),
				"slug":           str("hello"),
				"name":           str("hello"),
				"entrypoint":     str(nil),
				"import_map":     str(nil),
				"static_files":   tftypes.NewValue(list, nil),
				"verify_jwt":     tftypes.NewValue(tftypes.Bool, nil),
				"id":             str("function-id"),
				"version":        tftypes.NewValue(tftypes.Number, 1),
				"status":         str("ACTIVE"),
				"checksum":       str(nil),
				"local_checksum": str(nil),
				"created_at":     str(nil),
				"updated_at":     str(nil),
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := providerserver.NewProtocol6(New("test")())()
			resp, err := server.UpgradeResourceState(t.Context(), &tfprotov6.UpgradeResourceStateRequest{
				TypeName: "supabase_edge_function",
				Version:  0,
				RawState: &tfprotov6.RawState{JSON: []byte(tc.state)},
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range resp.Diagnostics {
				t.Errorf("unexpected diagnostic: %s: %s", d.Summary, d.Detail)
			}
			if resp.UpgradedState == nil {
				t.Fatal("no upgraded state returned")
			}

			typ := testResourceSchema(t, NewEdgeFunctionResource()).Type().TerraformType(t.Context())
			value, err := resp.UpgradedState.Unmarshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]tftypes.Value
			if err := value.As(&got); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Errorf("got %d attributes, want %d", len(got), len(tc.want))
			}
			for attr, want := range tc.want {
				if !got[attr].Equal(want) {
					t.Errorf("%s = %s, want %s", attr, got[attr], want)
				}
			}
		})
	}
}

func TestMillisToRFC3339(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		millis int64
		want   string
	}{
		"whole second":           {millis: 1767225600000, want: "2026-01-01T00:00:00Z"},
		"milliseconds are cut":   {millis: 1767225600999, want: "2026-01-01T00:00:00Z"},
		"start of the Unix time": {millis: 0, want: "1970-01-01T00:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := millisToRFC3339(tc.millis).ValueString(); got != tc.want {
				t.Errorf("millisToRFC3339(%d) = %q, want %q", tc.millis, got, tc.want)
			}
		})
	}
}
