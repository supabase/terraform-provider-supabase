package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/supabase/terraform-provider-supabase/examples"
)

// guideConfig joins the snippets of the getting started guide the way a reader
// puts them in one directory. The guide's required_providers block is left out,
// because the test harness supplies the provider itself, and a version constraint
// on a registry release has nothing to install here.
func guideConfig(t *testing.T, parts ...string) string {
	t.Helper()

	_, providerBlock, found := strings.Cut(parts[0], `provider "supabase"`)
	if !found {
		t.Fatal(`the guide's provider.tf has no provider "supabase" block`)
	}
	parts[0] = `provider "supabase"` + providerBlock
	return strings.Join(parts, "\n")
}

// setupGuideEnv points the provider at server, the way the guide does through
// the environment, and sets the input variables the guide's snippets declare.
// Go forbids t.Setenv in parallel tests, so tests that call it can't be parallel.
func setupGuideEnv(t *testing.T, server *httptest.Server, vars map[string]string) {
	t.Helper()

	t.Setenv("SUPABASE_ACCESS_TOKEN", "test")
	t.Setenv("SUPABASE_API_ENDPOINT", server.URL)
	t.Setenv("TF_VAR_organization_id", "example-org-id")
	t.Setenv("TF_VAR_database_password", "example-password")
	for name, value := range vars {
		t.Setenv("TF_VAR_"+name, value)
	}
}

// newGuideServer serves the given JSON replies by GET path and fails the test
// on any other request, so a guide that needs an unexpected call is caught.
func newGuideServer(t *testing.T, replies map[string]any) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply, ok := replies[r.URL.Path]
		if !ok || r.Method != http.MethodGet {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(reply); err != nil {
			t.Errorf("encoding reply: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// The getting started guide's snippets are embedded in the guide, so these tests
// plan them as a reader would, against a stand-in API, to catch a snippet that no
// longer validates or plans.

func TestGuideGettingStarted_createProject(t *testing.T) {
	// Planning a new project makes no API calls: everything that reads the API
	// depends on the project, so it waits until apply.
	server := newGuideServer(t, nil)
	setupGuideEnv(t, server, nil)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		// The guide uses a write-only argument, which needs Terraform 1.11.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: guideConfig(
					t,
					examples.GuideGettingStartedProviderConfig,
					examples.GuideGettingStartedMainConfig,
					examples.GuideGettingStartedVariablesConfig,
					examples.GuideGettingStartedSettingsConfig,
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("supabase_project.production", plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction("supabase_settings.production", plancheck.ResourceActionCreate),
					},
				},
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// expectGuideProjectImport checks the import metadata in addition to the action.
type expectGuideProjectImport struct{}

func (expectGuideProjectImport) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address == "supabase_project.production" && rc.Change != nil &&
			rc.Change.Importing != nil && rc.Change.Importing.ID == testProjectRef {
			return
		}
	}
	resp.Error = errors.New("expected a planned import of the project")
}

func TestGuideGettingStarted_importProject(t *testing.T) {
	server := newGuideServer(t, map[string]any{
		projectApiPath: map[string]any{
			"id":              testProjectRef,
			"organization_id": "example-org-id",
			"name":            "tf-example",
			"region":          "ap-southeast-1",
		},
		legacyApiKeysApiPath: map[string]any{"enabled": false},
		billingApiPath:       map[string]any{"selected_addons": []any{}, "available_addons": []any{}},
	})
	setupGuideEnv(t, server, map[string]string{"linked_project": testProjectRef})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		// The guide uses a write-only argument, which needs Terraform 1.11.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: guideConfig(
					t,
					examples.GuideGettingStartedProviderConfig,
					examples.GuideGettingStartedMainImportConfig,
					`variable "organization_id" { type = string }`,
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						expectGuideProjectImport{},
						plancheck.ExpectResourceAction("supabase_project.production", plancheck.ResourceActionNoop),
					},
				},
				PlanOnly: true,
			},
		},
	})
}

func TestGuideGettingStarted_branches(t *testing.T) {
	server := newGuideServer(t, map[string]any{
		branchesApiPath: []any{
			map[string]any{"id": testBranchUUID, "project_ref": testBranchRef, "git_branch": "preview", "is_default": false},
			map[string]any{"id": "11111111-1111-4111-8111-111111111111", "project_ref": testProjectRef, "git_branch": "main", "is_default": true},
		},
	})
	setupGuideEnv(t, server, map[string]string{"project_ref": testProjectRef})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		// The guide uses a write-only argument, which needs Terraform 1.11.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: guideConfig(
					t,
					examples.GuideGettingStartedProviderConfig,
					examples.GuideGettingStartedMainConfig,
					examples.GuideGettingStartedVariablesConfig,
					examples.GuideGettingStartedSettingsConfig,
					examples.GuideGettingStartedBranchesConfig,
				),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					// Only the preview branch gets settings, and not the default one.
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(`supabase_settings.branch["`+testBranchRef+`"]`, plancheck.ResourceActionCreate),
					},
				},
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}
