package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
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
	"github.com/supabase/terraform-provider-supabase/internal/acctest"
)

func testAccBranchLiveVariables(organizationID, projectName, gitBranch string, persistent bool) config.Variables {
	return config.Variables{
		"organization_id": config.StringVariable(organizationID),
		"project_name":    config.StringVariable(projectName),
		"git_branch":      config.StringVariable(gitBranch),
		"persistent":      config.BoolVariable(persistent),
	}
}

func TestAccBranchResource_basic(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	projectResourceName := "supabase_project.test"
	resourceName := "supabase_branch.test"
	projectName := acctest.RandomName()
	gitBranch := "develop"

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables: testAccBranchLiveVariables(organizationID, projectName, gitBranch, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.CompareValuePairs(
						resourceName, tfjsonpath.New("parent_project_ref"),
						projectResourceName, tfjsonpath.New("id"),
						compare.ValuesSame(),
					),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("git_branch"), knownvalue.StringExact(gitBranch)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("region"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("persistent"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database"), knownvalue.ObjectExact(map[string]knownvalue.Check{
						"id":         knownvalue.NotNull(),
						"host":       knownvalue.NotNull(),
						"port":       knownvalue.NotNull(),
						"user":       knownvalue.NotNull(),
						"password":   knownvalue.NotNull(),
						"jwt_secret": knownvalue.NotNull(),
						"version":    knownvalue.StringRegexp(regexp.MustCompile(`.+`)),
						"status":     knownvalue.StringExact(string(api.BranchDetailResponseStatusACTIVEHEALTHY)),
					})),
				},
			},
			// ImportState testing
			{
				ConfigDirectory:   config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables:   testAccBranchLiveVariables(organizationID, projectName, gitBranch, false),
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: testAccBranchImportStateID(resourceName),
			},
		},
	})
}

// testAccBranchImportStateID returns the import ID of a branch, in the form <project_ref>/<branch_id>.
func testAccBranchImportStateID(resourceName string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[resourceName]
		if !ok {
			return "", fmt.Errorf("resource %s not found in state", resourceName)
		}
		return rs.Primary.Attributes["parent_project_ref"] + "/" + rs.Primary.ID, nil
	}
}

func TestAccBranchResource_update(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_branch.test"
	projectName := acctest.RandomName()

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables: testAccBranchLiveVariables(organizationID, projectName, "develop", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("git_branch"), knownvalue.StringExact("develop")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("persistent"), knownvalue.Bool(false)),
				},
			},
			// Update git_branch
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables: testAccBranchLiveVariables(organizationID, projectName, "feature", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("git_branch"), knownvalue.StringExact("feature")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("persistent"), knownvalue.Bool(false)),
				},
			},
			// Update persistent
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables: testAccBranchLiveVariables(organizationID, projectName, "feature", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("git_branch"), knownvalue.StringExact("feature")),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("persistent"), knownvalue.Bool(true)),
				},
			},
			// ImportState testing
			{
				ConfigDirectory:   config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables:   testAccBranchLiveVariables(organizationID, projectName, "feature", true),
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: testAccBranchImportStateID(resourceName),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func TestAccBranchResource_deletedOutOfBand(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_branch.test"
	vars := testAccBranchLiveVariables(organizationID, acctest.RandomName(), "develop", false)
	var branchID string

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables: vars,
				Check: func(s *terraform.State) error {
					rs, ok := s.RootModule().Resources[resourceName]
					if !ok {
						return fmt.Errorf("resource %s not found in state", resourceName)
					}
					branchID = rs.Primary.ID
					return nil
				},
			},
			// After the branch is deleted outside Terraform, Read removes it from state, so Terraform plans to
			// create it again.
			{
				PreConfig: func() {
					client, err := sweeperClient()
					if err != nil {
						t.Fatal(err)
					}
					resp, err := client.V1DeleteABranchWithResponse(t.Context(), branchID, &api.V1DeleteABranchParams{})
					if err != nil {
						t.Fatalf("deleting the branch outside Terraform: %v", err)
					}
					if resp.StatusCode() != http.StatusOK {
						t.Fatalf("deleting the branch outside Terraform: got status %d: %s", resp.StatusCode(), resp.Body)
					}
				},
				ConfigDirectory: config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables: vars,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestBranchResource_CreateWaitsForBranchToBecomeActive(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		// statuses are returned by successive branch detail requests. The last one repeats.
		statuses []api.BranchDetailResponseStatus
		// createTimeout sets timeouts.create when not empty.
		createTimeout string
		wantErr       string
	}{
		"waits until the branch is healthy": {
			statuses: []api.BranchDetailResponseStatus{
				api.BranchDetailResponseStatusUNKNOWN,
				api.BranchDetailResponseStatusCOMINGUP,
				api.BranchDetailResponseStatusACTIVEHEALTHY,
			},
		},
		"fails when the branch fails to start": {
			statuses: []api.BranchDetailResponseStatus{
				api.BranchDetailResponseStatusCOMINGUP,
				api.BranchDetailResponseStatusINITFAILED,
			},
			wantErr: "terminal state: INIT_FAILED",
		},
		"fails when the branch is not healthy within timeouts.create": {
			statuses:      []api.BranchDetailResponseStatus{api.BranchDetailResponseStatusCOMINGUP},
			createTimeout: "1s",
			wantErr:       "did not become active: timeout while waiting for state to become 'ACTIVE_HEALTHY'",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var mu sync.Mutex
			detailRequests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == branchesApiPath:
					fmt.Fprintf(w, `[{"id":"%s","name":"main","is_default":true,"parent_project_ref":"%s","project_ref":"%s"}]`,
						testThirdPartyAuthUUID, testProjectRef, testProjectRef)
				case r.Method == http.MethodPost && r.URL.Path == branchesApiPath:
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode POST body: %v", err)
					}
					if want := map[string]any{"branch_name": "develop", "git_branch": "develop"}; !maps.Equal(body, want) {
						t.Errorf("POST body = %v, want %v", body, want)
					}
					w.WriteHeader(http.StatusCreated)
					fmt.Fprintf(w, `{"id":"%s","name":"develop","git_branch":"develop","parent_project_ref":"%s","project_ref":"%s","persistent":false}`,
						testBranchUUID, testProjectRef, testBranchRef)
				case r.Method == http.MethodGet && r.URL.Path == branchApiPath:
					status := tc.statuses[min(detailRequests, len(tc.statuses)-1)]
					detailRequests++
					// Like the API, report the Postgres version only once the branch is up.
					version := ""
					if status == api.BranchDetailResponseStatusACTIVEHEALTHY {
						version = "supabase-postgres-17.6.1.000"
					}
					fmt.Fprintf(w, `{"ref":"%s","db_host":"db.%s.supabase.co","db_port":5432,"db_user":"postgres","db_pass":"secret","jwt_secret":"jwt","postgres_version":"%s","status":"%s"}`,
						testBranchRef, testBranchRef, version, status)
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

			r := new(BranchResource{client: client})
			s := testResourceSchema(t, r)
			req := fwresource.CreateRequest{
				Plan: tfsdk.Plan{Schema: s, Raw: testBranchPlanValue(t, s, tc.createTimeout)},
			}
			resp := new(fwresource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)}})
			r.Create(t.Context(), req, resp)

			// The id is in state even when the wait fails, so Terraform taints the branch instead of losing it.
			var id types.String
			resp.Diagnostics.Append(resp.State.GetAttribute(t.Context(), path.Root("id"), &id)...)
			if id.ValueString() != testBranchUUID {
				t.Errorf("id = %q, want %q", id.ValueString(), testBranchUUID)
			}

			if tc.wantErr != "" {
				if !resp.Diagnostics.HasError() {
					t.Fatalf("expected error containing %q", tc.wantErr)
				}
				if got := resp.Diagnostics.Errors()[0].Detail(); !strings.Contains(got, tc.wantErr) {
					t.Errorf("error = %q, want it to contain %q", got, tc.wantErr)
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}

			var got BranchResourceModel
			resp.Diagnostics.Append(resp.State.Get(t.Context(), &got)...)
			var gotDB BranchDatabaseModel
			resp.Diagnostics.Append(got.Database.As(t.Context(), &gotDB, basetypes.ObjectAsOptions{})...)
			if resp.Diagnostics.HasError() {
				t.Fatalf("reading state: %v", resp.Diagnostics)
			}
			if got.GitBranch.ValueString() != "develop" || got.ParentProjectRef.ValueString() != testProjectRef || got.Persistent.ValueBool() {
				t.Errorf("state = git_branch %s, parent_project_ref %s, persistent %s; want develop, %s, false",
					got.GitBranch, got.ParentProjectRef, got.Persistent, testProjectRef)
			}
			wantDB := BranchDatabaseModel{
				Id:        types.StringValue(testBranchRef),
				Host:      types.StringValue("db." + testBranchRef + ".supabase.co"),
				Port:      types.Int64Value(5432),
				User:      types.StringValue("postgres"),
				Password:  types.StringValue("secret"),
				JwtSecret: types.StringValue("jwt"),
				Version:   types.StringValue("supabase-postgres-17.6.1.000"),
				Status:    types.StringValue(string(api.BranchDetailResponseStatusACTIVEHEALTHY)),
			}
			if gotDB != wantDB {
				t.Errorf("database = %+v, want %+v", gotDB, wantDB)
			}

			// State comes from the poll that saw the branch healthy, not from a later request.
			mu.Lock()
			defer mu.Unlock()
			if detailRequests != len(tc.statuses) {
				t.Errorf("branch detail requests = %d, want %d", detailRequests, len(tc.statuses))
			}
		})
	}
}

// testBranchPlanValue builds a plan for a branch on git branch "develop", with timeouts.create set when createTimeout
// is not empty.
func testBranchPlanValue(t *testing.T, s schema.Schema, createTimeout string) tftypes.Value {
	t.Helper()
	objType, ok := s.Type().TerraformType(t.Context()).(tftypes.Object)
	if !ok {
		t.Fatalf("schema type is not an object")
	}
	values := map[string]tftypes.Value{}
	for name, typ := range objType.AttributeTypes {
		values[name] = tftypes.NewValue(typ, nil)
	}
	values["git_branch"] = tftypes.NewValue(tftypes.String, "develop")
	values["parent_project_ref"] = tftypes.NewValue(tftypes.String, testProjectRef)
	if createTimeout != "" {
		timeoutsType, ok := objType.AttributeTypes["timeouts"].(tftypes.Object)
		if !ok {
			t.Fatalf("timeouts type is not an object")
		}
		values["timeouts"] = tftypes.NewValue(timeoutsType, map[string]tftypes.Value{
			"create": tftypes.NewValue(tftypes.String, createTimeout),
		})
	}
	return tftypes.NewValue(objType, values)
}

func TestBranchResource_UpdateFailsWhenDatabaseReadFails(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == branchApiPath:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode PATCH body: %v", err)
			}
			if want := map[string]any{"branch_name": "feature", "git_branch": "feature"}; !maps.Equal(body, want) {
				t.Errorf("PATCH body = %v, want %v", body, want)
			}
			fmt.Fprintf(w, `{"id":"%s","name":"feature","git_branch":"feature","parent_project_ref":"%s","project_ref":"%s","persistent":false}`,
				testBranchUUID, testProjectRef, testBranchRef)
		case r.Method == http.MethodGet && r.URL.Path == branchApiPath:
			// A 403 is not retried, which keeps the test fast.
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"forbidden"}`))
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

	r := new(BranchResource{client: client})
	s := testResourceSchema(t, r)
	prior := tfsdk.State{Schema: s, Raw: testObjectValue(t, s, map[string]string{
		"id":                 testBranchUUID,
		"git_branch":         "develop",
		"parent_project_ref": testProjectRef,
	})}
	req := fwresource.UpdateRequest{
		Plan: tfsdk.Plan{Schema: s, Raw: testObjectValue(t, s, map[string]string{
			"id":                 testBranchUUID,
			"git_branch":         "feature",
			"parent_project_ref": testProjectRef,
		})},
		State: prior,
	}
	resp := new(fwresource.UpdateResponse{State: prior})
	r.Update(t.Context(), req, resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("expected an error when reading the branch database fails")
	}
	if got, want := resp.Diagnostics.Errors()[0].Detail(), "unable to read branch database, got status 403"; !strings.Contains(got, want) {
		t.Errorf("error = %q, want it to contain %q", got, want)
	}
}

func TestBranchResource_ImportState(t *testing.T) {
	t.Parallel()
	s := testResourceSchema(t, NewBranchResource())

	// A nil client proves ImportState never calls the API: Terraform calls Read afterwards.
	resp := &fwresource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: testObjectValue(t, s, nil)}}
	(&BranchResource{}).ImportState(t.Context(), fwresource.ImportStateRequest{ID: testProjectRef + "/" + testBranchUUID}, resp)
	var id, projectRef types.String
	resp.Diagnostics.Append(resp.State.GetAttribute(t.Context(), path.Root("id"), &id)...)
	resp.Diagnostics.Append(resp.State.GetAttribute(t.Context(), path.Root("parent_project_ref"), &projectRef)...)
	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected error: %v", resp.Diagnostics)
	}
	if id.ValueString() != testBranchUUID || projectRef.ValueString() != testProjectRef {
		t.Fatalf("state id = %q, parent_project_ref = %q; want %q and %q", id.ValueString(), projectRef.ValueString(), testBranchUUID, testProjectRef)
	}

	resp = &fwresource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: testObjectValue(t, s, nil)}}
	(&BranchResource{}).ImportState(t.Context(), fwresource.ImportStateRequest{ID: testBranchUUID}, resp)
	if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "Invalid Import ID" {
		t.Fatalf("expected Invalid Import ID without a project ref, got %v", resp.Diagnostics)
	}
}

// After an import, state holds only the branch ID and parent project ref, so Read fills in the rest from the API.
func TestBranchResource_ReadAfterImport(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == branchApiPath:
			fmt.Fprintf(w, `{"ref":%q,"db_host":"db.example.com","db_port":5432,"postgres_version":"15.1","status":"ACTIVE_HEALTHY"}`, testBranchRef)
		case r.Method == http.MethodGet && r.URL.Path == branchesApiPath:
			fmt.Fprintf(w, `[{"id":%q,"name":"feature","git_branch":"feature","parent_project_ref":%q,"project_ref":%q,"persistent":true,"is_default":false,"status":"FUNCTIONS_DEPLOYED","with_data":false,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}]`,
				testBranchUUID, testProjectRef, testBranchRef)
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

	r := new(BranchResource{client: client})
	s := testResourceSchema(t, r)
	prior := tfsdk.State{Schema: s, Raw: testObjectValue(t, s, map[string]string{
		"id":                 testBranchUUID,
		"parent_project_ref": testProjectRef,
	})}
	resp := &fwresource.ReadResponse{State: prior}
	r.Read(t.Context(), fwresource.ReadRequest{State: prior}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("unexpected error: %v", resp.Diagnostics)
	}

	var got BranchResourceModel
	resp.Diagnostics.Append(resp.State.Get(t.Context(), &got)...)
	if got.GitBranch.ValueString() != "feature" {
		t.Errorf("git_branch = %q, want %q", got.GitBranch.ValueString(), "feature")
	}
	if !got.Persistent.ValueBool() {
		t.Errorf("persistent = %v, want true", got.Persistent)
	}
	if got.ParentProjectRef.ValueString() != testProjectRef {
		t.Errorf("parent_project_ref = %q, want %q", got.ParentProjectRef.ValueString(), testProjectRef)
	}
}
