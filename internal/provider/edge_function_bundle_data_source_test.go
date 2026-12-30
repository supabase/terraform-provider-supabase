package provider

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/supabase/terraform-provider-supabase/examples"
)

// Plans the embedded documentation example against a function tree in a temporary directory. Terraform copies only the
// configuration into its working directory, so the example's path.module is replaced with the tree's location.
func TestAccEdgeFunctionBundleDataSource_example(t *testing.T) {
	dir := writeTestFiles(t, t.TempDir(), map[string]string{
		"supabase/functions/hello/index.ts":               `import { cors } from "../_shared/cors.ts"; Deno.serve(() => new Response(cors));`,
		"supabase/functions/hello/deno.json":              `{"imports": {}}`,
		"supabase/functions/hello/templates/welcome.html": `<p>Hello</p>`,
		"supabase/functions/_shared/cors.ts":              `export const cors = "*";`,
	})
	config := strings.ReplaceAll(examples.EdgeFunctionBundleDataSourceConfig, "${path.module}", dir)
	dataSource := "data.supabase_edge_function_bundle.hello"

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config:             offlineProviderConfig + config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectKnownValue("supabase_edge_function.hello", tfjsonpath.New("bundle").AtMapKey("files"), knownvalue.SetExact([]knownvalue.Check{
							knownvalue.StringExact("_shared/cors.ts"),
							knownvalue.StringExact("hello/deno.json"),
							knownvalue.StringExact("hello/index.ts"),
							knownvalue.StringExact("hello/templates/welcome.html"),
						})),
						plancheck.ExpectKnownValue("supabase_edge_function.hello", tfjsonpath.New("local_checksum"), knownvalue.StringRegexp(regexp.MustCompile(`^[0-9a-f]{64}$`))),
					},
				},
			},
			{
				Config: offlineProviderConfig + strings.Split(config, `resource "supabase_edge_function"`)[0],
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(dataSource, tfjsonpath.New("import_map"), knownvalue.StringExact("hello/deno.json")),
					statecheck.ExpectKnownValue(dataSource, tfjsonpath.New("files"), knownvalue.SetSizeExact(4)),
					statecheck.ExpectKnownValue(dataSource, tfjsonpath.New("checksum"), knownvalue.StringRegexp(regexp.MustCompile(`^[0-9a-f]{64}$`))),
				},
			},
		},
	})
}

func TestAccEdgeFunctionBundleDataSource_errors(t *testing.T) {
	dir := writeTestFiles(t, t.TempDir(), map[string]string{
		"hello/index.ts":   `import "../_shared/missing.ts";`,
		"ok/index.ts":      `export {};`,
		"ok/data/a.json":   `{}`,
		"other/index.ts":   `export {};`,
		"_shared/cors.ts":  `export {};`,
		"_shared/other.ts": `export {};`,
	})
	bundleDataSourceConfig := func(entrypoint, include string) string {
		return offlineProviderConfig + `
data "supabase_edge_function_bundle" "test" {
  source_dir = "` + dir + `"
  entrypoint = "` + entrypoint + `"
  include    = ` + include + `
}
`
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config:      bundleDataSourceConfig("hello/index.ts", "null"),
				ExpectError: regexp.MustCompile(`imports "\.\./_shared/missing\.ts", but[\s\S]*doesn't exist`),
			},
			{
				Config:      bundleDataSourceConfig("ok/index.ts", `["ok/templates/**"]`),
				ExpectError: regexp.MustCompile(`include pattern "ok/templates/\*\*" matches no files`),
			},
			// A conditional element that comes out null is skipped rather than failing as a pattern that matches nothing.
			{
				Config: bundleDataSourceConfig("ok/index.ts", `[false ? "ok/templates/**" : null, "ok/data/*.json"]`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.supabase_edge_function_bundle.test", tfjsonpath.New("files"), knownvalue.SetExact([]knownvalue.Check{
						knownvalue.StringExact("ok/data/a.json"),
						knownvalue.StringExact("ok/index.ts"),
					})),
				},
			},
		},
	})
}

// The resource takes either a bundle or an entrypoint, and a bundle's files can't be mixed with import_map or
// static_files.
func TestAccEdgeFunctionResource_bundleConflicts(t *testing.T) {
	dir := writeTestFiles(t, t.TempDir(), map[string]string{"hello/index.ts": `export {};`})
	bundle, err := buildEdgeFunctionBundle(dir, "hello/index.ts", nil)
	if err != nil {
		t.Fatal(err)
	}
	// The resource plans to deploy the checksum the data source read.
	checksum := bundle.Checksum()
	edgeFunctionResourceConfig := func(arguments string) string {
		return offlineProviderConfig + `
data "supabase_edge_function_bundle" "hello" {
  source_dir = "` + dir + `"
  entrypoint = "hello/index.ts"
}

resource "supabase_edge_function" "hello" {
  project_ref = "mayuaycdtijbctgqbycg"
  slug        = "hello"
  ` + arguments + `
}
`
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config:      edgeFunctionResourceConfig(`bundle = data.supabase_edge_function_bundle.hello` + "\n" + `entrypoint = "` + dir + `/hello/index.ts"`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config:      edgeFunctionResourceConfig(""),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Exactly one of these attributes must be configured: \[entrypoint,bundle\]`),
			},
			{
				Config:      edgeFunctionResourceConfig(`bundle = data.supabase_edge_function_bundle.hello` + "\n" + `static_files = ["` + dir + `/hello/*.ts"]`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config:             edgeFunctionResourceConfig(`bundle = data.supabase_edge_function_bundle.hello`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectKnownValue("supabase_edge_function.hello", tfjsonpath.New("local_checksum"), knownvalue.StringExact(checksum)),
					},
				},
			},
		},
	})
}
