package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/supabase/cli/pkg/api"
	"gopkg.in/h2non/gock.v1"

	"github.com/supabase/terraform-provider-supabase/internal/acctest"
)

func mockMultipartBodyResponse(t *testing.T, projectRef, slug, entrypointPath string, files map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	headers := textproto.MIMEHeader{}
	headers.Set("Content-Disposition", `form-data; name="metadata"`)
	headers.Set("Content-Type", "application/json")
	pw, err := writer.CreatePart(headers)
	if err != nil {
		t.Fatalf("Failed to create metadata part: %v", err)
	}
	meta := bundleMetadata{EntrypointPath: entrypointPath}
	if err := json.NewEncoder(pw).Encode(meta); err != nil {
		t.Fatalf("Failed to encode metadata: %v", err)
	}

	for filename, content := range files {
		fh := textproto.MIMEHeader{}
		fh.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
		pw, err := writer.CreatePart(fh)
		if err != nil {
			t.Fatalf("Failed to create file part: %v", err)
		}
		if _, err := pw.Write([]byte(content)); err != nil {
			t.Fatalf("Failed to write file content: %v", err)
		}
	}

	if err := writer.Close(); err != nil {
		t.Fatalf("Failed to close multipart writer: %v", err)
	}

	gock.New(defaultApiEndpoint).
		Get(fmt.Sprintf("/v1/projects/%s/functions/%s/body", projectRef, slug)).
		MatchHeader("Accept", "multipart/form-data").
		Reply(http.StatusOK).
		SetHeader("Content-Type", writer.FormDataContentType()).
		Body(&buf)
}

// testAccEdgeFunctionSlug returns a function slug with a random suffix, so tests that deploy functions to the shared
// project don't use the same slug.
func testAccEdgeFunctionSlug() string {
	return "test-function-" + testAccUniqueSuffix()
}

// testAccEdgeFunctionLiveVariables returns the variables of the test-fixtures/EdgeFunction/own_project configuration.
// basic and update create their own project. On the shared project, update failed when it ran with the other tests:
// after its first update the API reported version 3, not 2. It passed when run alone, so the project's history,
// probably the functions the import tests deploy and delete first, changes the version the API reports.
func testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, entrypoint string, name *string, verifyJwt *bool) config.Variables {
	vars := config.Variables{
		"organization_id": config.StringVariable(organizationID),
		"project_name":    config.StringVariable(projectName),
		"slug":            config.StringVariable(slug),
		"entrypoint":      config.StringVariable(entrypoint),
	}
	if name != nil {
		vars["name"] = config.StringVariable(*name)
	}
	if verifyJwt != nil {
		vars["verify_jwt"] = config.BoolVariable(*verifyJwt)
	}
	return vars
}

func testAccEdgeFunctionSharedVariables(projectRef, slug, entrypoint string, name *string, verifyJwt *bool) config.Variables {
	vars := config.Variables{
		"project_ref": config.StringVariable(projectRef),
		"slug":        config.StringVariable(slug),
		"entrypoint":  config.StringVariable(entrypoint),
	}
	if name != nil {
		vars["name"] = config.StringVariable(*name)
	}
	if verifyJwt != nil {
		vars["verify_jwt"] = config.BoolVariable(*verifyJwt)
	}
	return vars
}

func writeTestEntrypoint(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "index.ts")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("Failed to write entrypoint file: %v", err)
	}
	return path
}

func TestAccEdgeFunctionResource_basic(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	projectResourceName := "supabase_project.test"
	resourceName := "supabase_edge_function.test"
	projectName := acctest.RandomName()
	slug := testAccEdgeFunctionSlug()
	entrypoint := writeTestEntrypoint(t, `Deno.serve((req) => new Response("Hello"));`)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/own_project/"),
				ConfigVariables: testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, entrypoint, nil, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.CompareValuePairs(
						resourceName, tfjsonpath.New("project_ref"),
						projectResourceName, tfjsonpath.New("id"),
						compare.ValuesSame(),
					),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("slug"), knownvalue.StringExact(slug)),
					// name defaults to the slug when not specified
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(slug)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("entrypoint"), knownvalue.StringExact(entrypoint)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("import_map"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("static_files"), knownvalue.Null()),
					// verify_jwt takes the API default when not specified
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("verify_jwt"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("status"), knownvalue.StringExact("ACTIVE")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("version"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("checksum"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("local_checksum"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("created_at"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("updated_at"), knownvalue.NotNull()),
				},
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func TestAccEdgeFunctionResource_update(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_edge_function.test"
	projectName := acctest.RandomName()
	slug := testAccEdgeFunctionSlug()
	entrypoint := writeTestEntrypoint(t, `Deno.serve((req) => new Response("Hello"));`)
	updatedEntrypoint := writeTestEntrypoint(t, `Deno.serve((req) => new Response("Updated"));`)
	anotherEntrypoint := writeTestEntrypoint(t, `Deno.serve((req) => new Response("Again"));`)
	updatedName := "Renamed function"

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/own_project/"),
				ConfigVariables: testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, entrypoint, nil, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("version"), knownvalue.Int64Exact(1)),
				},
			},
			// Update entrypoint (new source deploys a new version)
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/own_project/"),
				ConfigVariables: testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, updatedEntrypoint, nil, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("entrypoint"), knownvalue.StringExact(updatedEntrypoint)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("version"), knownvalue.Int64Exact(2)),
				},
			},
			// Update name
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/own_project/"),
				ConfigVariables: testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, updatedEntrypoint, &updatedName, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("slug"), knownvalue.StringExact(slug)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(updatedName)),
				},
			},
			// Disable JWT verification (deploys a new version)
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/own_project/"),
				ConfigVariables: testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, updatedEntrypoint, &updatedName, new(false)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("verify_jwt"), knownvalue.Bool(false)),
				},
			},
			// Removing the argument keeps the current setting
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/own_project/"),
				ConfigVariables: testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, updatedEntrypoint, &updatedName, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionNoop),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("verify_jwt"), knownvalue.Bool(false)),
				},
			},
			// Removing the argument while the source changes still redeploys with false.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/own_project/"),
				ConfigVariables: testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, anotherEntrypoint, &updatedName, nil),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("verify_jwt"), knownvalue.Bool(false)),
				},
			},
			// Re-enable JWT verification
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/own_project/"),
				ConfigVariables: testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, updatedEntrypoint, &updatedName, new(true)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("verify_jwt"), knownvalue.Bool(true)),
				},
			},
			// Editing the entrypoint in place redeploys, although the configuration is unchanged.
			{
				PreConfig: func() {
					if err := os.WriteFile(updatedEntrypoint, []byte(`Deno.serve((req) => new Response("Edited"));`), 0o600); err != nil {
						t.Fatalf("editing the entrypoint: %v", err)
					}
				},
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/own_project/"),
				ConfigVariables: testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, updatedEntrypoint, &updatedName, new(true)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(resourceName, tfjsonpath.New("version")),
						plancheck.ExpectUnknownValue(resourceName, tfjsonpath.New("status")),
						plancheck.ExpectUnknownValue(resourceName, tfjsonpath.New("checksum")),
						plancheck.ExpectUnknownValue(resourceName, tfjsonpath.New("updated_at")),
					},
				},
			},
		},
	})
}

// testAccEdgeFunctionFixtureDir returns the absolute path of the basic fixture so
// tests can t.Chdir (import downloads source relative to the working directory)
// without breaking the relative ConfigDirectory lookup.
func testAccEdgeFunctionFixtureDir(t *testing.T) config.TestStepConfigFunc {
	t.Helper()
	dir, err := filepath.Abs("test-fixtures/EdgeFunction/basic")
	if err != nil {
		t.Fatalf("Failed to resolve fixture dir: %v", err)
	}
	return config.StaticDirectory(dir)
}

// testAccEdgeFunctionImportStateID returns the import ID of a function, made of projectRef and the function's slug.
func testAccEdgeFunctionImportStateID(projectRef, functionResource string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		fn, ok := s.RootModule().Resources[functionResource]
		if !ok {
			return "", fmt.Errorf("resource %s not found in state", functionResource)
		}
		return fmt.Sprintf("%s/%s", projectRef, fn.Primary.Attributes["slug"]), nil
	}
}

func TestAccEdgeFunctionResource_import(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	// The test changes the working directory with t.Chdir, so it can't run in parallel. It still uses the shared
	// project.
	resourceName := "supabase_edge_function.test"
	projectRef := testAccSharedProject(t, organizationID)
	slug := testAccEdgeFunctionSlug()
	entrypointContent := `Deno.serve((req) => new Response("Hello from import"));`
	entrypoint := writeTestEntrypoint(t, entrypointContent)
	fixture := testAccEdgeFunctionFixtureDir(t)
	// A non-default verify_jwt checks that import reads it back from the API.
	vars := testAccEdgeFunctionSharedVariables(projectRef, slug, entrypoint, nil, new(false))

	// chdir to a temp directory so downloaded files don't pollute the repo
	t.Chdir(t.TempDir())
	expectedEntrypoint := filepath.Join(".", "supabase", "functions", slug, "index.ts")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				ConfigDirectory: fixture,
				ConfigVariables: vars,
			},
			// ImportState testing (downloads the deployed source)
			{
				ConfigDirectory:         fixture,
				ConfigVariables:         vars,
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       testAccEdgeFunctionImportStateID(projectRef, resourceName),
				ImportStateVerifyIgnore: []string{"entrypoint", "import_map", "static_files", "local_checksum"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("expected 1 imported state, got %d", len(states))
					}
					if got := states[0].Attributes["entrypoint"]; got != expectedEntrypoint {
						return fmt.Errorf("entrypoint: got %q, want %q", got, expectedEntrypoint)
					}
					if _, ok := states[0].Attributes["import_map"]; ok {
						return fmt.Errorf("expected import_map to be unset")
					}
					content, err := os.ReadFile(expectedEntrypoint)
					if err != nil {
						return fmt.Errorf("expected entrypoint file at %s: %w", expectedEntrypoint, err)
					}
					if string(content) != entrypointContent {
						return fmt.Errorf("entrypoint content mismatch: got %q, want %q", content, entrypointContent)
					}
					return nil
				},
			},
		},
	})
}

func TestAccEdgeFunctionResource_importWithExistingFiles(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	// The test changes the working directory with t.Chdir, so it can't run in parallel. It still uses the shared
	// project.
	resourceName := "supabase_edge_function.test"
	projectRef := testAccSharedProject(t, organizationID)
	slug := testAccEdgeFunctionSlug()
	originalContent := "// original content - must not be overwritten"
	entrypoint := writeTestEntrypoint(t, `Deno.serve((req) => new Response("Downloaded"));`)
	fixture := testAccEdgeFunctionFixtureDir(t)
	vars := testAccEdgeFunctionSharedVariables(projectRef, slug, entrypoint, nil, nil)

	t.Chdir(t.TempDir())

	// Pre-create the output file to trigger collision detection
	existingFile := filepath.Join(".", "supabase", "functions", slug, "index.ts")
	if err := os.MkdirAll(filepath.Dir(existingFile), 0o755); err != nil {
		t.Fatalf("Failed to create output dir: %v", err)
	}
	if err := os.WriteFile(existingFile, []byte(originalContent), 0o600); err != nil {
		t.Fatalf("Failed to write existing file: %v", err)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				ConfigDirectory: fixture,
				ConfigVariables: vars,
			},
			{
				ConfigDirectory:         fixture,
				ConfigVariables:         vars,
				ResourceName:            resourceName,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       testAccEdgeFunctionImportStateID(projectRef, resourceName),
				ImportStateVerifyIgnore: []string{"entrypoint", "import_map", "static_files", "local_checksum"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("expected 1 imported state, got %d", len(states))
					}
					if _, ok := states[0].Attributes["entrypoint"]; ok {
						return fmt.Errorf("expected entrypoint to be unset after a collision")
					}
					content, err := os.ReadFile(existingFile)
					if err != nil {
						return fmt.Errorf("existing file should still exist at %s: %w", existingFile, err)
					}
					if string(content) != originalContent {
						return fmt.Errorf("existing file was modified: got %q, want %q", content, originalContent)
					}
					matches, err := filepath.Glob(filepath.Join(".", "supabase", "functions", ".tf-import-*"))
					if err != nil {
						return fmt.Errorf("glob error: %w", err)
					}
					if len(matches) > 0 {
						return fmt.Errorf("temp directory residue found: %v", matches)
					}
					return nil
				},
			},
		},
	})
}

func TestAccEdgeFunctionResource_ImportFallback(t *testing.T) {
	defer gock.OffAll()

	testFunctionID := uuid.New().String()
	functionSlug := "fallback-func"
	fallbackFuncFunctionApiPath := functionsApiPath + "/" + functionSlug
	fallbackFuncBodyApiPath := fallbackFuncFunctionApiPath + "/body"

	tmpDir := t.TempDir()
	t.Chdir(tmpDir)

	entrypointPath := filepath.Join(tmpDir, "deploy-src", "index.ts")
	if err := os.MkdirAll(filepath.Dir(entrypointPath), 0o755); err != nil {
		t.Fatalf("Failed to create deploy-src dir: %v", err)
	}
	if err := os.WriteFile(entrypointPath, []byte(`Deno.serve((req) => new Response("Hello"));`), 0o600); err != nil {
		t.Fatalf("Failed to write entrypoint file: %v", err)
	}

	testConfig := fmt.Sprintf(`
resource "supabase_edge_function" "fallback" {
  project_ref = "%s"
  slug        = "%s"
  entrypoint  = "%s"
}
`, testProjectRef, functionSlug, entrypointPath)

	createdAt := int64(1234567890)
	verifyJwt := true
	updatedAt := int64(1234567890)

	gock.New(defaultApiEndpoint).
		Post(deployFunctionApiPath).
		Reply(http.StatusCreated).
		JSON(api.DeployFunctionResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.DeployFunctionResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: &createdAt,
			UpdatedAt: &updatedAt,
		})

	gock.New(defaultApiEndpoint).
		Get(fallbackFuncFunctionApiPath).
		Reply(http.StatusOK).
		JSON(api.FunctionSlugResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.FunctionSlugResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: 1234567890,
			UpdatedAt: 1234567890,
		})

	gock.New(defaultApiEndpoint).
		Get(fallbackFuncFunctionApiPath).
		Reply(http.StatusOK).
		JSON(api.FunctionSlugResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.FunctionSlugResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: 1234567890,
			UpdatedAt: 1234567890,
		})

	gock.New(defaultApiEndpoint).
		Get(fallbackFuncFunctionApiPath).
		Reply(http.StatusOK).
		JSON(api.FunctionSlugResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.FunctionSlugResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: 1234567890,
			UpdatedAt: 1234567890,
		})

	gock.New(defaultApiEndpoint).
		Get(fallbackFuncBodyApiPath).
		Reply(http.StatusInternalServerError).
		BodyString("Internal Server Error")

	gock.New(defaultApiEndpoint).
		Get(fallbackFuncFunctionApiPath).
		Reply(http.StatusOK).
		JSON(api.FunctionSlugResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.FunctionSlugResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: 1234567890,
			UpdatedAt: 1234567890,
		})

	gock.New(defaultApiEndpoint).
		Delete(fallbackFuncFunctionApiPath).
		Reply(http.StatusOK)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("supabase_edge_function.fallback", "id", testFunctionID),
				),
			},
			{
				ResourceName:            "supabase_edge_function.fallback",
				ImportState:             true,
				ImportStateId:           fmt.Sprintf("%s/%s", testProjectRef, functionSlug),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"entrypoint", "import_map", "static_files", "local_checksum"},
			},
		},
	})
}

func TestAccEdgeFunctionResource_ImportSlugDotDot(t *testing.T) {
	// Slug ".." should be rejected by validation before any API call.
	// No gock mocks needed since it fails at the slug validation stage.
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "supabase_edge_function" "test" {
  project_ref = "proj"
  slug        = "x"
  entrypoint  = "x.ts"
}
`,
				ResourceName:      "supabase_edge_function.test",
				ImportState:       true,
				ImportStateId:     "proj/..",
				ExpectError:       regexp.MustCompile(`path separators or traversal segments`),
				ImportStateVerify: false,
			},
		},
	})
}

func TestAccEdgeFunctionResource_ImportSlugDot(t *testing.T) {
	// Slug "." should be rejected by validation before any API call.
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "supabase_edge_function" "test" {
  project_ref = "proj"
  slug        = "x"
  entrypoint  = "x.ts"
}
`,
				ResourceName:      "supabase_edge_function.test",
				ImportState:       true,
				ImportStateId:     "proj/.",
				ExpectError:       regexp.MustCompile(`path separators or traversal segments`),
				ImportStateVerify: false,
			},
		},
	})
}

func TestAccEdgeFunctionResource_ImportDotDotEntrypoint(t *testing.T) {
	// When the bundle metadata returns entrypointPath="..", downloadFunctionSource
	// should reject it with the "invalid entrypoint path" error.
	// ImportState gracefully degrades to metadata-only import with a warning.
	defer gock.OffAll()

	testFunctionID := uuid.New().String()
	functionSlug := "dotdot-ep"
	dotDotEpFunctionApiPath := functionsApiPath + "/" + functionSlug

	tmpDir := t.TempDir()
	t.Chdir(tmpDir)

	entrypointPath := filepath.Join(tmpDir, "deploy-src", "index.ts")
	if err := os.MkdirAll(filepath.Dir(entrypointPath), 0o755); err != nil {
		t.Fatalf("Failed to create deploy-src dir: %v", err)
	}
	if err := os.WriteFile(entrypointPath, []byte(`Deno.serve((req) => new Response("Hello"));`), 0o600); err != nil {
		t.Fatalf("Failed to write entrypoint file: %v", err)
	}

	testConfig := fmt.Sprintf(`
resource "supabase_edge_function" "dotdot" {
  project_ref = "%s"
  slug        = "%s"
  entrypoint  = "%s"
}
`, testProjectRef, functionSlug, entrypointPath)

	createdAt := int64(1234567890)
	verifyJwt := true
	updatedAt := int64(1234567890)

	gock.New(defaultApiEndpoint).
		Post(deployFunctionApiPath).
		Reply(http.StatusCreated).
		JSON(api.DeployFunctionResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.DeployFunctionResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: &createdAt,
			UpdatedAt: &updatedAt,
		})

	gock.New(defaultApiEndpoint).
		Get(dotDotEpFunctionApiPath).
		Reply(http.StatusOK).
		JSON(api.FunctionSlugResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.FunctionSlugResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: 1234567890,
			UpdatedAt: 1234567890,
		})

	gock.New(defaultApiEndpoint).
		Get(dotDotEpFunctionApiPath).
		Reply(http.StatusOK).
		JSON(api.FunctionSlugResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.FunctionSlugResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: 1234567890,
			UpdatedAt: 1234567890,
		})

	gock.New(defaultApiEndpoint).
		Get(dotDotEpFunctionApiPath).
		Reply(http.StatusOK).
		JSON(api.FunctionSlugResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.FunctionSlugResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: 1234567890,
			UpdatedAt: 1234567890,
		})

	mockMultipartBodyResponse(t, testProjectRef, functionSlug, "..", map[string]string{
		"..": `Deno.serve((req) => new Response("Hello"));`,
	})

	gock.New(defaultApiEndpoint).
		Get(dotDotEpFunctionApiPath).
		Reply(http.StatusOK).
		JSON(api.FunctionSlugResponse{
			Id:        testFunctionID,
			Slug:      functionSlug,
			Name:      functionSlug,
			Status:    api.FunctionSlugResponseStatusACTIVE,
			VerifyJwt: &verifyJwt,
			Version:   1,
			CreatedAt: 1234567890,
			UpdatedAt: 1234567890,
		})

	gock.New(defaultApiEndpoint).
		Delete(dotDotEpFunctionApiPath).
		Reply(http.StatusOK)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("supabase_edge_function.dotdot", "id", testFunctionID),
				),
			},
			{
				ResourceName:            "supabase_edge_function.dotdot",
				ImportState:             true,
				ImportStateId:           fmt.Sprintf("%s/%s", testProjectRef, functionSlug),
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"entrypoint", "import_map", "static_files", "local_checksum"},
			},
		},
	})
}

// The import map and static file paths come from another resource, so they are unknown when Terraform plans.
func TestAccEdgeFunctionResource_generatedInputs(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_edge_function.test"
	projectName := acctest.RandomName()
	checksumChanged := statecheck.CompareValue(compare.ValuesDiffer())
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("Failed to write %s: %v", name, err)
		}
		return path
	}
	entrypoint := write("index.ts", `Deno.serve((req) => new Response("Hello"));`)
	importMap := write("deno.json", `{"imports":{}}`)
	updatedImportMap := write("deno-updated.json", `{"imports":{"std/":"https://deno.land/std@0.224.0/"}}`)
	staticFile := write("data.json", `{"greeting":"hello"}`)
	slug := testAccEdgeFunctionSlug()

	variables := func(importMapPath string) config.Variables {
		vars := testAccEdgeFunctionLiveVariables(organizationID, projectName, slug, entrypoint, nil, nil)
		vars["import_map"] = config.StringVariable(importMapPath)
		vars["static_file"] = config.StringVariable(staticFile)
		return vars
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create. The test framework also checks that planning again afterwards shows no changes.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/generated-inputs/"),
				ConfigVariables: variables(importMap),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("status"), knownvalue.StringExact("ACTIVE")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("version"), knownvalue.Int64Exact(1)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("import_map"), knownvalue.StringExact(importMap)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("local_checksum"), knownvalue.NotNull()),
					checksumChanged.AddStateValue(resourceName, tfjsonpath.New("local_checksum")),
				},
			},
			// Changing the import map redeploys the function, even though its path is unknown during the plan.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/generated-inputs/"),
				ConfigVariables: variables(updatedImportMap),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("import_map"), knownvalue.StringExact(updatedImportMap)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("version"), knownvalue.Int64Exact(2)),
					checksumChanged.AddStateValue(resourceName, tfjsonpath.New("local_checksum")),
				},
			},
		},
	})
}

func TestLocalChecksumPlanModifier(t *testing.T) {
	t.Parallel()

	s := testResourceSchema(t, new(edgeFunctionResource))
	objType, ok := s.Type().TerraformType(t.Context()).(tftypes.Object)
	if !ok {
		t.Fatal("schema type is not an object")
	}
	listType := tftypes.List{ElementType: tftypes.String}

	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return path
	}
	entrypoint := write("index.ts", "Deno.serve(() => new Response('ok'));")
	importMap := write("deno.json", "{}")
	staticFile := write("data.json", `{"a":1}`)
	missing := filepath.Join(dir, "missing.ts")

	known := func(v string) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	unknown := tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	null := tftypes.NewValue(tftypes.String, nil)
	list := func(elems ...tftypes.Value) tftypes.Value { return tftypes.NewValue(listType, elems) }
	unknownList := tftypes.NewValue(listType, tftypes.UnknownValue)
	nullList := tftypes.NewValue(listType, nil)

	// modify runs the plan modifier on a plan holding the given inputs.
	modify := func(entry, importMapValue, staticFiles tftypes.Value) *planmodifier.StringResponse {
		t.Helper()
		values := make(map[string]tftypes.Value, len(objType.AttributeTypes))
		for name, typ := range objType.AttributeTypes {
			values[name] = tftypes.NewValue(typ, nil)
		}
		values["entrypoint"] = entry
		values["import_map"] = importMapValue
		values["static_files"] = staticFiles

		req := planmodifier.StringRequest{
			Plan:      tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(objType, values)},
			PlanValue: types.StringValue("stale"),
		}
		resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}
		localChecksumPlanModifier{}.PlanModifyString(t.Context(), req, resp)
		return resp
	}

	tests := map[string]struct {
		entrypoint, importMap, staticFiles tftypes.Value
		wantUnknown                        bool
		wantError                          bool
	}{
		"entrypoint only":                    {known(entrypoint), null, nullList, false, false},
		"entrypoint, import map and static":  {known(entrypoint), known(importMap), list(known(staticFile)), false, false},
		"unknown entrypoint":                 {unknown, null, nullList, true, false},
		"unknown import map":                 {known(entrypoint), unknown, nullList, true, false},
		"unknown static files list":          {known(entrypoint), null, unknownList, true, false},
		"unknown static files element":       {known(entrypoint), null, list(unknown), true, false},
		"known and unknown static files":     {known(entrypoint), null, list(known(staticFile), unknown), true, false},
		"unknown import map and static file": {known(entrypoint), unknown, list(unknown), true, false},
		"missing entrypoint file":            {known(missing), null, nullList, false, true},
		"missing import map file":            {known(entrypoint), known(missing), nullList, false, true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			resp := modify(tc.entrypoint, tc.importMap, tc.staticFiles)

			if got := resp.Diagnostics.HasError(); got != tc.wantError {
				t.Fatalf("error = %v, want %v: %v", got, tc.wantError, resp.Diagnostics)
			}
			if tc.wantError {
				return
			}
			if resp.PlanValue.IsUnknown() != tc.wantUnknown {
				t.Fatalf("plan value unknown = %v, want %v (value %s)", resp.PlanValue.IsUnknown(), tc.wantUnknown, resp.PlanValue)
			}
			if !tc.wantUnknown && resp.PlanValue.ValueString() == "" {
				t.Fatal("expected a checksum")
			}
		})
	}

	t.Run("checksum covers the import map", func(t *testing.T) {
		t.Parallel()
		without := modify(known(entrypoint), null, nullList).PlanValue
		with := modify(known(entrypoint), known(importMap), nullList).PlanValue
		if without.Equal(with) {
			t.Fatal("adding an import map should change the checksum")
		}
	})
}

func TestDeployEdgeFunction_VerifyJwt(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		planned  types.Bool
		wantSent any // nil means verify_jwt is left out of the metadata.
		response string
		want     types.Bool
	}{
		"enabled": {
			planned:  types.BoolValue(true),
			wantSent: true,
			response: `,"verify_jwt":true`,
			want:     types.BoolValue(true),
		},
		"disabled": {
			planned:  types.BoolValue(false),
			wantSent: false,
			response: `,"verify_jwt":false`,
			want:     types.BoolValue(false),
		},
		"unset uses the API default": {
			planned:  types.BoolUnknown(),
			response: `,"verify_jwt":true`,
			want:     types.BoolValue(true),
		},
		"unset and missing from response": {
			planned: types.BoolUnknown(),
			want:    types.BoolNull(),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != deployFunctionApiPath {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				var meta map[string]any
				mr, err := r.MultipartReader()
				if err != nil {
					t.Errorf("read multipart body: %v", err)
				}
				for mr != nil {
					part, err := mr.NextPart()
					if err != nil {
						if !errors.Is(err, io.EOF) {
							t.Errorf("read multipart part: %v", err)
						}
						break
					}
					if part.FormName() == "metadata" {
						if err := json.NewDecoder(part).Decode(&meta); err != nil {
							t.Errorf("decode metadata: %v", err)
						}
					}
				}
				if got := meta["verify_jwt"]; got != tc.wantSent {
					t.Errorf("metadata verify_jwt = %v, want %v", got, tc.wantSent)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","slug":"%s","name":"%s","status":"ACTIVE","version":1%s}`,
					testThirdPartyAuthUUID, functionSlug, functionSlug, tc.response)
			}))
			defer server.Close()

			client, err := api.NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}

			data := EdgeFunctionResourceModel{
				ProjectRef:  types.StringValue(testProjectRef),
				Slug:        types.StringValue(functionSlug),
				Entrypoint:  types.StringValue(writeTestEntrypoint(t, `Deno.serve((req) => new Response("Hello"));`)),
				ImportMap:   types.StringNull(),
				StaticFiles: types.ListNull(types.StringType),
				VerifyJwt:   tc.planned,
			}
			if diags := deployEdgeFunction(t.Context(), &data, client); diags.HasError() {
				t.Fatalf("deployEdgeFunction: %v", diags)
			}
			if !data.VerifyJwt.Equal(tc.want) {
				t.Errorf("verify_jwt = %v, want %v", data.VerifyJwt, tc.want)
			}
		})
	}
}

func TestReadEdgeFunction_VerifyJwt(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		response string
		prior    types.Bool
		want     types.Bool
	}{
		"disabled in API": {
			response: `,"verify_jwt":false`,
			prior:    types.BoolValue(true),
			want:     types.BoolValue(false),
		},
		"enabled in API": {
			response: `,"verify_jwt":true`,
			prior:    types.BoolValue(false),
			want:     types.BoolValue(true),
		},
		"missing from response keeps prior value": {
			prior: types.BoolValue(false),
			want:  types.BoolValue(false),
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != functionApiPath {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"id":"%s","slug":"%s","name":"%s","status":"ACTIVE","version":1,"created_at":1,"updated_at":1%s}`,
					testThirdPartyAuthUUID, functionSlug, functionSlug, tc.response)
			}))
			defer server.Close()

			client, err := api.NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}

			data := EdgeFunctionResourceModel{
				ProjectRef: types.StringValue(testProjectRef),
				Slug:       types.StringValue(functionSlug),
				VerifyJwt:  tc.prior,
			}
			found, diags := readEdgeFunction(t.Context(), &data, client)
			if diags.HasError() {
				t.Fatalf("readEdgeFunction: %v", diags)
			}
			if !found {
				t.Fatal("expected the function to be found")
			}
			if !data.VerifyJwt.Equal(tc.want) {
				t.Errorf("verify_jwt = %v, want %v", data.VerifyJwt, tc.want)
			}
		})
	}
}

// Writes a function that imports a module from a sibling directory, laid out as in a
// Supabase project, and returns the functions directory.
func writeTestFunctionTree(t *testing.T) string {
	t.Helper()
	functions := filepath.Join(t.TempDir(), "supabase", "functions")
	files := map[string]string{
		"hello/index.ts":   `import { greet } from "../_shared/greet.ts"; Deno.serve(() => new Response(greet()));`,
		"hello/deno.json":  `{"imports":{}}`,
		"_shared/greet.ts": `export const greet = () => "Hello";`,
	}
	for name, content := range files {
		file := filepath.Join(functions, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return functions
}

func TestAccEdgeFunctionResource_sourceRoot(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_edge_function.test"
	projectRef := testAccSharedProject(t, organizationID)
	slug := testAccEdgeFunctionSlug()
	functions := writeTestFunctionTree(t)
	vars := func(sourceRoot config.Variable) config.Variables {
		return config.Variables{
			"project_ref":   config.StringVariable(projectRef),
			"slug":          config.StringVariable(slug),
			"functions_dir": config.StringVariable(functions),
			"source_root":   sourceRoot,
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Without source_root the import of ../_shared/greet.ts doesn't resolve, so bundling fails.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/source-root/"),
				ConfigVariables: vars(config.StringVariable("")),
				ExpectError:     regexp.MustCompile(`Unable to deploy edge function`),
			},
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/EdgeFunction/source-root/"),
				ConfigVariables: vars(config.StringVariable(functions)),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("status"), knownvalue.StringExact("ACTIVE")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("source_root"), knownvalue.StringExact(functions)),
				},
			},
		},
	})
}

func TestDeployEdgeFunction_SourceRoot(t *testing.T) {
	t.Parallel()

	functions := writeTestFunctionTree(t)
	sharedPattern := filepath.Join(functions, "_shared", "*.ts")

	for name, tc := range map[string]struct {
		sourceRoot   types.String
		wantFiles    []string
		wantMetadata map[string]any
	}{
		"relative to source_root": {
			sourceRoot: types.StringValue(functions),
			wantFiles:  []string{"_shared/greet.ts", "hello/deno.json", "hello/index.ts"},
			wantMetadata: map[string]any{
				"entrypoint_path": "hello/index.ts",
				"import_map_path": "hello/deno.json",
				"static_patterns": []any{"_shared/*.ts"},
			},
		},
		"unchanged without source_root": {
			sourceRoot: types.StringNull(),
			wantFiles:  []string{filepath.Join(functions, "_shared", "greet.ts"), "deno.json", "index.ts"},
			wantMetadata: map[string]any{
				"entrypoint_path": "index.ts",
				"import_map_path": "deno.json",
				"static_patterns": []any{sharedPattern},
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var gotFiles []string
			var gotMetadata map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mr, err := r.MultipartReader()
				if err != nil {
					t.Errorf("read multipart body: %v", err)
				}
				for mr != nil {
					part, err := mr.NextPart()
					if err != nil {
						if !errors.Is(err, io.EOF) {
							t.Errorf("read multipart part: %v", err)
						}
						break
					}
					switch part.FormName() {
					case "metadata":
						if err := json.NewDecoder(part).Decode(&gotMetadata); err != nil {
							t.Errorf("decode metadata: %v", err)
						}
					case "file":
						gotFiles = append(gotFiles, getPartPath(part.Header))
					}
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				fmt.Fprintf(w, `{"id":"%s","slug":"%s","name":"%s","status":"ACTIVE","version":1}`,
					testThirdPartyAuthUUID, functionSlug, functionSlug)
			}))
			defer server.Close()

			client, err := api.NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			data := EdgeFunctionResourceModel{
				ProjectRef:  types.StringValue(testProjectRef),
				Slug:        types.StringValue(functionSlug),
				Entrypoint:  types.StringValue(filepath.Join(functions, "hello", "index.ts")),
				ImportMap:   types.StringValue(filepath.Join(functions, "hello", "deno.json")),
				StaticFiles: types.ListValueMust(types.StringType, []attr.Value{types.StringValue(sharedPattern)}),
				SourceRoot:  tc.sourceRoot,
				VerifyJwt:   types.BoolUnknown(),
			}
			if diags := deployEdgeFunction(t.Context(), &data, client); diags.HasError() {
				t.Fatalf("deployEdgeFunction: %v", diags)
			}

			slices.Sort(gotFiles)
			if !slices.Equal(gotFiles, tc.wantFiles) {
				t.Errorf("uploaded files = %v, want %v", gotFiles, tc.wantFiles)
			}
			for key, want := range tc.wantMetadata {
				if got := gotMetadata[key]; fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("metadata %s = %v, want %v", key, got, want)
				}
			}
		})
	}
}

func TestComputeLocalChecksum_SourceRoot(t *testing.T) {
	t.Parallel()

	functions := writeTestFunctionTree(t)
	model := func(sourceRoot types.String, staticPattern string) *EdgeFunctionResourceModel {
		return &EdgeFunctionResourceModel{
			Entrypoint:  types.StringValue(filepath.Join(functions, "hello", "index.ts")),
			ImportMap:   types.StringNull(),
			StaticFiles: types.ListValueMust(types.StringType, []attr.Value{types.StringValue(staticPattern)}),
			SourceRoot:  sourceRoot,
		}
	}
	shared := filepath.Join(functions, "_shared", "*.ts")

	without, diags := computeLocalChecksum(t.Context(), model(types.StringNull(), shared))
	if diags.HasError() {
		t.Fatalf("without source_root: %v", diags)
	}
	withRoot, diags := computeLocalChecksum(t.Context(), model(types.StringValue(functions), shared))
	if diags.HasError() {
		t.Fatalf("with source_root: %v", diags)
	}
	withParent, diags := computeLocalChecksum(t.Context(), model(types.StringValue(filepath.Dir(functions)), shared))
	if diags.HasError() {
		t.Fatalf("with the parent as source_root: %v", diags)
	}
	if without == withRoot || withRoot == withParent {
		t.Errorf("checksums should change with source_root: %s, %s, %s", without, withRoot, withParent)
	}

	// A file outside source_root fails the plan
	outside := filepath.Join(t.TempDir(), "elsewhere.ts")
	if err := os.WriteFile(outside, []byte(`export {};`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, diags = computeLocalChecksum(t.Context(), model(types.StringValue(filepath.Join(functions, "hello")), shared))
	if !diags.HasError() || !regexp.MustCompile(`_shared.*is outside source_root`).MatchString(diags[0].Detail()) {
		t.Errorf("a static file pattern outside source_root: got %v", diags)
	}
	_, diags = computeLocalChecksum(t.Context(), model(types.StringValue(functions), outside))
	if !diags.HasError() || !regexp.MustCompile(`elsewhere\.ts is outside source_root`).MatchString(diags[0].Detail()) {
		t.Errorf("a file outside source_root: got %v", diags)
	}
}

func TestUploadPath_Symlinks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	root := filepath.Join(dir, "functions")
	if err := os.MkdirAll(filepath.Join(root, "hello"), 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(root, "hello", "data.json")
	outside := filepath.Join(dir, "secret.json")
	for _, file := range []string{inside, outside} {
		if err := os.WriteFile(file, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	toOutside := filepath.Join(root, "hello", "to-outside.json")
	toInside := filepath.Join(root, "hello", "to-inside.json")
	if err := os.Symlink(outside, toOutside); err != nil {
		t.Skipf("symlinks not supported here: %v", err)
	}
	if err := os.Symlink(inside, toInside); err != nil {
		t.Fatal(err)
	}
	linkedRoot := filepath.Join(dir, "linked-functions")
	if err := os.Symlink(root, linkedRoot); err != nil {
		t.Fatal(err)
	}

	if _, err := uploadPath(root, toOutside, "legacy"); err == nil {
		t.Errorf("a symlink to a file outside source_root was accepted")
	}
	if got, err := uploadPath(root, toInside, "legacy"); err != nil || got != "hello/to-inside.json" {
		t.Errorf("a symlink to a file inside source_root = %q, %v", got, err)
	}
	if got, err := uploadPath(linkedRoot, filepath.Join(linkedRoot, "hello", "data.json"), "legacy"); err != nil || got != "hello/data.json" {
		t.Errorf("a file under a symlinked source_root = %q, %v", got, err)
	}
	// The system follows symlinks before applying ".."
	if err := os.MkdirAll(filepath.Join(dir, "elsewhere"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(root, "hello", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "hello", "secret.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	throughLink := filepath.Join(root, "hello", "link") + string(filepath.Separator) + ".." + string(filepath.Separator) + "secret.json"
	if _, err := uploadPath(root, throughLink, "legacy"); err == nil {
		t.Errorf("a path whose .. follows a symlink out of source_root was accepted")
	}
	if got, err := uploadPath("", toOutside, "legacy"); err != nil || got != "legacy" {
		t.Errorf("without source_root symlinks are followed as before: %q, %v", got, err)
	}
}

func TestUploadPath(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "functions")
	for name, tc := range map[string]struct {
		sourceRoot, file, want string
		wantErr                bool
	}{
		"legacy name without a root": {sourceRoot: "", file: "a/b/index.ts", want: "legacy"},
		"inside the root":            {sourceRoot: root, file: filepath.Join(root, "hello", "index.ts"), want: "hello/index.ts"},
		"cleaned before checking":    {sourceRoot: root, file: filepath.Join(root, "hello", "..", "_shared", "x.ts"), want: "_shared/x.ts"},
		"a sibling of the root":      {sourceRoot: root, file: filepath.Join(filepath.Dir(root), "other", "x.ts"), wantErr: true},
		"a prefix is not inside":     {sourceRoot: root, file: root + "-other/x.ts", wantErr: true},
		"the root itself":            {sourceRoot: root, file: root, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := uploadPath(tc.sourceRoot, tc.file, "legacy")
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Errorf("uploadPath = %q, %v; want %q, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
