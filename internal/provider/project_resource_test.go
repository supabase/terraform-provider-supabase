package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/supabase/cli/pkg/api"
	"github.com/supabase/terraform-provider-supabase/internal/acctest"
	"gopkg.in/h2non/gock.v1"
)

func TestAccProjectResource_basic(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_project.test"
	rName := acctest.RandomName()

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Project/basic/"),
				ConfigVariables: config.Variables{
					"name":            config.StringVariable(rName),
					"organization_id": config.StringVariable(organizationID),
				},
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(rName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("instance_size"), knownvalue.StringExact("micro")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database_password"), knownvalue.StringExact("barbaz")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("legacy_api_keys_enabled"), knownvalue.Bool(false)),
				},
			},
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Project/basic/"),
				ConfigVariables: config.Variables{
					"name":            config.StringVariable(rName),
					"organization_id": config.StringVariable(organizationID),
				},
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,

				// database_password and force_destroy are not returned by the API
				ImportStateVerifyIgnore: []string{"database_password", "force_destroy"},
			},
		},
	})
}

func TestAccProjectResource_update(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_project.test"
	rName := acctest.RandomName()

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Project/basic/"),
				ConfigVariables: config.Variables{
					"name":            config.StringVariable(rName),
					"organization_id": config.StringVariable(organizationID),
				},
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(rName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("instance_size"), knownvalue.StringExact("micro")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database_password"), knownvalue.StringExact("barbaz")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("legacy_api_keys_enabled"), knownvalue.Bool(false)),
				},
			},
			// Update password
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Project/basic/"),
				ConfigVariables: config.Variables{
					"name":              config.StringVariable(rName),
					"organization_id":   config.StringVariable(organizationID),
					"database_password": config.StringVariable("barbaznew"),
				},
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(rName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("instance_size"), knownvalue.StringExact("micro")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database_password"), knownvalue.StringExact("barbaznew")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("legacy_api_keys_enabled"), knownvalue.Bool(false)),
				},
			},
			// Update instance size testing
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Project/basic/"),
				ConfigVariables: config.Variables{
					"name":              config.StringVariable(rName),
					"organization_id":   config.StringVariable(organizationID),
					"database_password": config.StringVariable("barbaznew"),
					"instance_size":     config.StringVariable("16xlarge"),
				},
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(rName)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("instance_size"), knownvalue.StringExact("16xlarge")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database_password"), knownvalue.StringExact("barbaznew")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("legacy_api_keys_enabled"), knownvalue.Bool(false)),
				},
			},
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Project/basic/"),
				ConfigVariables: config.Variables{
					"name":              config.StringVariable(rName),
					"organization_id":   config.StringVariable(organizationID),
					"database_password": config.StringVariable("barbaznew"),
					"instance_size":     config.StringVariable("16xlarge"),
				},
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,

				// database_password and force_destroy are not returned by the API
				ImportStateVerifyIgnore: []string{"database_password", "force_destroy"},
			},
		},
	})
}

func TestAccProjectResource_legacyAPIKeysDeprecated(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	rName := acctest.RandomName()

	// legacyAPIKeysAlreadyDisabledRegex matches the error returned when legacy API keys
	// were already disabled, e.g.:
	//
	//	Unable to update legacy api keys, got error: {"message":"JWT based legacy (anon, service_role) API keys were already disabled on 2026-11-06T15:26:22.165832+00:00"}
	//
	// Terraform wraps long diagnostics across lines, so whitespace is matched with \s+.
	var legacyAPIKeysAlreadyDisabledRegex = regexp.MustCompile(
		`Unable\s+to\s+update\s+legacy\s+api\s+keys,\s+got\s+error:\s+\{"message":"JWT\s+based\s+legacy\s+\(anon,\s+service_role\)\s+API\s+keys\s+were\s+already\s+disabled\s+on\s+[^"]+"\}`,
	)

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Toggle legacy API keys
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Project/legacykeys/"),
				ConfigVariables: config.Variables{
					"name":            config.StringVariable(rName),
					"organization_id": config.StringVariable(organizationID),
				},
				ExpectError: legacyAPIKeysAlreadyDisabledRegex,
			},
		},
	})
}

func TestProjectResource_forceDestroy(t *testing.T) {
	t.Parallel()

	const (
		notReady = `{"message":"Project not ready for deletion"}`
		pausing  = `{"message":"Project abc is pausing and is not ready for deletion"}`
	)
	type reply struct {
		status int
		body   string
	}

	tests := map[string]struct {
		forceDestroy bool
		timeout      string  // Value of the delete timeout; empty uses the default.
		deletes      []reply // Responses to successive DELETE calls.
		repeatLast   bool    // Keep sending the last response once deletes is exhausted.
		wantDeletes  int     // Exact number of DELETE calls; 0 means at least two.
		wantErr      string  // Substring of the error; empty means no error.
	}{
		"deleted on first call": {
			deletes:     []reply{{http.StatusOK, `{}`}},
			wantDeletes: 1,
		},
		"not ready without force_destroy": {
			deletes:     []reply{{http.StatusBadRequest, notReady}},
			wantDeletes: 1,
			wantErr:     "unable to delete project",
		},
		"not ready with force_destroy is retried": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusBadRequest, notReady}, {http.StatusBadRequest, notReady}, {http.StatusOK, `{}`}},
			wantDeletes:  3,
		},
		"pausing message is retried": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusBadRequest, pausing}, {http.StatusOK, `{}`}},
			wantDeletes:  2,
		},
		"gone on retry": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusBadRequest, notReady}, {http.StatusNotFound, `{}`}},
			wantDeletes:  2,
		},
		"different error on retry": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusBadRequest, notReady}, {http.StatusInternalServerError, `{"message":"boom"}`}},
			wantDeletes:  2,
			wantErr:      "boom",
		},
		"unrelated bad request is not retried": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusBadRequest, `{"message":"nope"}`}},
			wantDeletes:  1,
			wantErr:      "unable to delete project: project (" + testProjectRef + ") bad request. Status code: 400, {\"message\":\"nope\"}",
		},
		"timeout while still not ready": {
			forceDestroy: true,
			timeout:      "50ms",
			deletes:      []reply{{http.StatusBadRequest, notReady}},
			repeatLast:   true,
			wantErr:      "still not ready for deletion after 50ms",
		},
		"not found on first call": {
			deletes:     []reply{{http.StatusNotFound, `{}`}},
			wantDeletes: 1,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var mu sync.Mutex
			var deletes int
			path := "/v1/projects/" + testProjectRef
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if r.Method != http.MethodDelete || r.URL.Path != path {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				idx := deletes
				deletes++
				if idx >= len(tc.deletes) {
					if !tc.repeatLast {
						t.Errorf("unexpected extra DELETE")
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					idx = len(tc.deletes) - 1
				}
				w.WriteHeader(tc.deletes[idx].status)
				_, _ = w.Write([]byte(tc.deletes[idx].body))
			}))
			defer server.Close()

			client, err := api.NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}

			r := &ProjectResource{client: client, deleteRetryInterval: time.Millisecond}
			s := testResourceSchema(t, r)
			raw := testObjectValue(t, s, map[string]string{"id": testProjectRef})
			vals := map[string]tftypes.Value{}
			if err := raw.As(&vals); err != nil {
				t.Fatal(err)
			}
			vals["force_destroy"] = tftypes.NewValue(tftypes.Bool, tc.forceDestroy)
			if tc.timeout != "" {
				timeoutsType, ok := vals["timeouts"].Type().(tftypes.Object)
				if !ok {
					t.Fatal("timeouts is not an object")
				}
				timeouts := map[string]tftypes.Value{}
				for attr, typ := range timeoutsType.AttributeTypes {
					timeouts[attr] = tftypes.NewValue(typ, nil)
				}
				timeouts["delete"] = tftypes.NewValue(tftypes.String, tc.timeout)
				vals["timeouts"] = tftypes.NewValue(timeoutsType, timeouts)
			}
			state := tfsdk.State{Schema: s, Raw: tftypes.NewValue(raw.Type(), vals)}

			resp := &fwresource.DeleteResponse{State: state}
			r.Delete(t.Context(), fwresource.DeleteRequest{State: state}, resp)

			if tc.wantErr == "" {
				if resp.Diagnostics.HasError() {
					t.Fatalf("unexpected error: %v", resp.Diagnostics)
				}
			} else {
				if !resp.Diagnostics.HasError() {
					t.Fatalf("expected error containing %q", tc.wantErr)
				}
				if got := resp.Diagnostics.Errors()[0].Detail(); !strings.Contains(got, tc.wantErr) {
					t.Errorf("error = %q, want it to contain %q", got, tc.wantErr)
				}
			}

			mu.Lock()
			defer mu.Unlock()
			if tc.wantDeletes > 0 && deletes != tc.wantDeletes {
				t.Errorf("DELETE calls = %d, want %d", deletes, tc.wantDeletes)
			}
			if tc.wantDeletes == 0 && deletes < 2 {
				t.Errorf("DELETE calls = %d, want at least 2", deletes)
			}
		})
	}
}

func projectResourceWriteOnlyConfig(password string, woVersion int64) string {
	return fmt.Sprintf(`resource "supabase_project" "test" {
  organization_id              = "continued-brown-smelt"
  name                         = "foo"
  database_password_wo         = "%s"
  database_password_wo_version = %d
  region                       = "us-east-1"
  instance_size                = "micro"
}
`, password, woVersion)
}

// matchJSONField asserts one field of a request body, so a mock can prove the
// write-only secret reached the API without restating the whole payload.
func matchJSONField(key, want string) gock.MatchFunc {
	return func(req *http.Request, _ *gock.Request) (bool, error) {
		if req.Body == nil {
			return false, nil
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return false, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			return false, err
		}
		return payload[key] == want, nil
	}
}

func persistProjectReadMocks() {
	// Anchored: gock matches paths as regexes, so an unanchored project path
	// would also swallow the billing and legacy-key reads below.
	gock.New(defaultApiEndpoint).
		Get(projectApiPath + "$").
		Persist().
		Reply(http.StatusOK).
		JSON(api.V1ProjectWithDatabaseResponse{
			Id:             testProjectRef,
			Name:           "foo",
			OrganizationId: "continued-brown-smelt",
			Region:         "us-east-1",
			Status:         api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY,
		})
	gock.New(defaultApiEndpoint).
		Get(legacyApiKeysApiPath).
		Persist().
		Reply(http.StatusOK).
		JSON(map[string]any{"enabled": false})
	gock.New(defaultApiEndpoint).
		Get(billingApiPath).
		Persist().
		Reply(http.StatusOK).
		JSON(map[string]any{
			"selected_addons": []map[string]any{
				{
					"type": "compute_instance",
					"variant": map[string]any{
						"id":    api.ListProjectAddonsResponseAvailableAddonsVariantsId0CiMicro,
						"name":  "Micro",
						"price": map[string]any{},
					},
				},
			},
			"available_addons": []map[string]any{},
		})
}

// The write-only password must never reach state, and because it is absent from
// state a rotation can only be driven by the companion version counter.
func TestAccProjectResource_WriteOnlyPassword(t *testing.T) {
	defer gock.OffAll()

	// Create sends the write-only value even though it is absent from the plan.
	gock.New(defaultApiEndpoint).
		Post(projectsApiPath).
		AddMatcher(matchJSONField("db_pass", "barbaz")).
		Reply(http.StatusCreated).
		JSON(api.V1ProjectResponse{Id: testProjectRef, Name: "foo"})
	// Bumping the version counter rotates the password.
	rotatePassword := gock.New(defaultApiEndpoint).
		Patch(dbPasswordApiPath).
		AddMatcher(matchJSONField("password", "barbaz")).
		Reply(http.StatusOK)
	gock.New(defaultApiEndpoint).
		Delete(projectApiPath).
		Reply(http.StatusOK).
		JSON(api.V1PostgrestConfigResponse{})
	persistProjectReadMocks()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		// Write-only attributes were introduced in Terraform 1.11.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: projectResourceWriteOnlyConfig("barbaz", 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("supabase_project.test", "id", testProjectRef),
					resource.TestCheckResourceAttr("supabase_project.test", "database_password_wo_version", "1"),
					// The secret is kept out of state; only the counter persists.
					resource.TestCheckNoResourceAttr("supabase_project.test", "database_password_wo"),
					resource.TestCheckNoResourceAttr("supabase_project.test", "database_password"),
					checkMockDone("password rotation", rotatePassword, false),
				),
			},
			{
				Config: projectResourceWriteOnlyConfig("barbaz", 2),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("supabase_project.test", "database_password_wo_version", "2"),
					resource.TestCheckNoResourceAttr("supabase_project.test", "database_password_wo"),
					checkMockDone("password rotation", rotatePassword, true),
				),
			},
		},
	})
}

// Migration must send the configured password and remove the old state secret.
// A failed rotation must leave the version unchanged so the next apply retries.
func TestAccProjectResource_PasswordMigration(t *testing.T) {
	defer gock.OffAll()
	gock.New(defaultApiEndpoint).
		Post(projectsApiPath).
		AddMatcher(matchJSONField("db_pass", "inline-initial")).
		Reply(http.StatusCreated).
		JSON(api.V1ProjectResponse{Id: testProjectRef, Name: "foo"})
	migrate := gock.New(defaultApiEndpoint).
		Patch(dbPasswordApiPath).
		AddMatcher(matchJSONField("password", "write-only-migrated")).
		Reply(http.StatusOK)
	failedRotation := gock.New(defaultApiEndpoint).
		Patch(dbPasswordApiPath).
		AddMatcher(matchJSONField("password", "write-only-rotated")).
		Reply(http.StatusForbidden).
		JSON(map[string]string{"message": "rotation denied"})
	retry := gock.New(defaultApiEndpoint).
		Patch(dbPasswordApiPath).
		AddMatcher(matchJSONField("password", "write-only-rotated")).
		Reply(http.StatusOK)
	inline := gock.New(defaultApiEndpoint).
		Patch(dbPasswordApiPath).
		AddMatcher(matchJSONField("password", "inline-final")).
		Reply(http.StatusOK)
	gock.New(defaultApiEndpoint).
		Delete(projectApiPath).
		Reply(http.StatusOK).
		JSON(api.V1PostgrestConfigResponse{})
	persistProjectReadMocks()

	inlineConfig := func(password string) string {
		return fmt.Sprintf(`resource "supabase_project" "test" {
  organization_id   = "continued-brown-smelt"
  name              = "foo"
  region            = "us-east-1"
  instance_size     = "micro"
  database_password = "%s"
}`, password)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: inlineConfig("inline-initial"),
				Check:  resource.TestCheckResourceAttr("supabase_project.test", "database_password", "inline-initial"),
			},
			{
				Config: projectResourceWriteOnlyConfig("write-only-migrated", 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkMockDone("migration", migrate, true),
					resource.TestCheckNoResourceAttr("supabase_project.test", "database_password"),
					resource.TestCheckNoResourceAttr("supabase_project.test", "database_password_wo"),
					resource.TestCheckResourceAttr("supabase_project.test", "database_password_wo_version", "1"),
				),
			},
			{
				Config:      projectResourceWriteOnlyConfig("write-only-rotated", 2),
				ExpectError: regexp.MustCompile(`rotation denied`),
			},
			{
				// Same version as the failed apply: it must still send the PATCH.
				Config: projectResourceWriteOnlyConfig("write-only-rotated", 2),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkMockDone("failed rotation", failedRotation, true),
					checkMockDone("rotation retry", retry, true),
					resource.TestCheckResourceAttr("supabase_project.test", "database_password_wo_version", "2"),
					resource.TestCheckNoResourceAttr("supabase_project.test", "database_password"),
					resource.TestCheckNoResourceAttr("supabase_project.test", "database_password_wo"),
				),
			},
			{
				Config: inlineConfig("inline-final"),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkMockDone("inline migration", inline, true),
					resource.TestCheckResourceAttr("supabase_project.test", "database_password", "inline-final"),
					resource.TestCheckNoResourceAttr("supabase_project.test", "database_password_wo"),
					resource.TestCheckNoResourceAttr("supabase_project.test", "database_password_wo_version"),
				),
			},
		},
	})
}

// gock.OffAll does not fail on a mock that was never called, so a test that
// needs a request to be sent must check the mock itself.
func checkMockDone(name string, mock *gock.Response, want bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := mock.Done(); got != want {
			return fmt.Errorf("%s mock done = %t, want %t", name, got, want)
		}
		return nil
	}
}

func TestAccProjectResource_PasswordExactlyOneOf(t *testing.T) {
	defer gock.OffAll()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: `resource "supabase_project" "test" {
  organization_id = "continued-brown-smelt"
  name            = "foo"
  region          = "us-east-1"
}`,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config: `resource "supabase_project" "test" {
  organization_id              = "continued-brown-smelt"
  name                         = "foo"
  region                       = "us-east-1"
  database_password            = "barbaz"
  database_password_wo         = "barbaz"
  database_password_wo_version = 1
}`,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config: `resource "supabase_project" "test" {
  organization_id      = "continued-brown-smelt"
  name                 = "foo"
  region               = "us-east-1"
  database_password_wo = "barbaz"
}`,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config: `resource "supabase_project" "test" {
  organization_id              = "continued-brown-smelt"
  name                         = "foo"
  region                       = "us-east-1"
  database_password            = "barbaz"
  database_password_wo_version = 1
}`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
		},
	})
}

func TestDatabasePasswordChanged(t *testing.T) {
	for _, tt := range []struct {
		name        string
		plan, state ProjectResourceModel
		want        bool
	}{{
		name:  "inline password unchanged",
		plan:  ProjectResourceModel{DatabasePassword: types.StringValue("a")},
		state: ProjectResourceModel{DatabasePassword: types.StringValue("a")},
		want:  false,
	}, {
		name:  "inline password rotated",
		plan:  ProjectResourceModel{DatabasePassword: types.StringValue("b")},
		state: ProjectResourceModel{DatabasePassword: types.StringValue("a")},
		want:  true,
	}, {
		// The secret is null in both plan and state, so only the counter can say.
		name:  "write-only version unchanged",
		plan:  ProjectResourceModel{DatabasePasswordWoVersion: types.Int64Value(1)},
		state: ProjectResourceModel{DatabasePasswordWoVersion: types.Int64Value(1)},
		want:  false,
	}, {
		name:  "write-only version bumped",
		plan:  ProjectResourceModel{DatabasePasswordWoVersion: types.Int64Value(2)},
		state: ProjectResourceModel{DatabasePasswordWoVersion: types.Int64Value(1)},
		want:  true,
	}, {
		name:  "migrating from inline to write-only rotates",
		plan:  ProjectResourceModel{DatabasePasswordWoVersion: types.Int64Value(1)},
		state: ProjectResourceModel{DatabasePassword: types.StringValue("a")},
		want:  true,
	}} {
		t.Run(tt.name, func(t *testing.T) {
			if got := databasePasswordChanged(&tt.plan, &tt.state); got != tt.want {
				t.Errorf("databasePasswordChanged() = %v, want %v", got, tt.want)
			}
		})
	}
}
