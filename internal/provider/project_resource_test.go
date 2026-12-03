package provider

import (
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
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/supabase/cli/pkg/api"
	"github.com/supabase/terraform-provider-supabase/internal/acctest"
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
