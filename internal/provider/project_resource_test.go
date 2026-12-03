package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sync"
	"testing"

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

	const notReady = `{"message":"Project not ready for deletion"}`
	type reply struct {
		status int
		body   string
	}

	tests := map[string]struct {
		forceDestroy bool
		deletes      []reply // Responses to successive DELETE calls.
		wantDeletes  int
		wantGets     int
		wantErr      bool
	}{
		"deleted on first call": {
			deletes:     []reply{{http.StatusOK, `{}`}},
			wantDeletes: 1,
		},
		"not ready without force_destroy": {
			deletes:     []reply{{http.StatusBadRequest, notReady}},
			wantDeletes: 1,
			wantErr:     true,
		},
		"not ready with force_destroy waits and retries": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusBadRequest, notReady}, {http.StatusOK, `{}`}},
			wantDeletes:  2,
			wantGets:     1,
		},
		"not ready with force_destroy, gone on retry": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusBadRequest, notReady}, {http.StatusNotFound, `{}`}},
			wantDeletes:  2,
			wantGets:     1,
		},
		"not ready with force_destroy, retry fails": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusBadRequest, notReady}, {http.StatusBadRequest, notReady}},
			wantDeletes:  2,
			wantGets:     1,
			wantErr:      true,
		},
		"unrelated bad request with force_destroy is not retried": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusBadRequest, `{"message":"nope"}`}},
			wantDeletes:  1,
			wantErr:      true,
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
			var deletes, gets int
			path := "/v1/projects/" + testProjectRef
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodDelete && r.URL.Path == path:
					if deletes >= len(tc.deletes) {
						t.Errorf("unexpected extra DELETE")
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					rep := tc.deletes[deletes]
					deletes++
					w.WriteHeader(rep.status)
					_, _ = w.Write([]byte(rep.body))
				case r.Method == http.MethodGet && r.URL.Path == path:
					gets++
					_, _ = fmt.Fprintf(w, `{"id":%q,"status":%q}`, testProjectRef, api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
				}
			}))
			defer server.Close()

			client, err := api.NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}

			r := &ProjectResource{client: client}
			s := testResourceSchema(t, r)
			raw := testObjectValue(t, s, map[string]string{"id": testProjectRef})
			vals := map[string]tftypes.Value{}
			if err := raw.As(&vals); err != nil {
				t.Fatal(err)
			}
			vals["force_destroy"] = tftypes.NewValue(tftypes.Bool, tc.forceDestroy)
			// A null timeouts block yields the default timeout.
			state := tfsdk.State{Schema: s, Raw: tftypes.NewValue(raw.Type(), vals)}

			resp := &fwresource.DeleteResponse{State: state}
			r.Delete(t.Context(), fwresource.DeleteRequest{State: state}, resp)

			if got := resp.Diagnostics.HasError(); got != tc.wantErr {
				t.Fatalf("error = %v, want %v: %v", got, tc.wantErr, resp.Diagnostics)
			}
			mu.Lock()
			defer mu.Unlock()
			if deletes != tc.wantDeletes {
				t.Errorf("DELETE calls = %d, want %d", deletes, tc.wantDeletes)
			}
			if gets != tc.wantGets {
				t.Errorf("GET calls = %d, want %d", gets, tc.wantGets)
			}
		})
	}
}
