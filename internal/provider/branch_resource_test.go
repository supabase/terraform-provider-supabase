package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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

	"github.com/supabase/terraform-provider-supabase/examples"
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

// testAccGitBranch returns a git branch name with a random suffix. Tests that create branches run at
// the same time in different projects, and creating branches with the same name at once failed with
// 409 "Failed to insert preview branch".
func testAccGitBranch(prefix string) string {
	return prefix + "-" + testAccUniqueSuffix()
}

func TestAccBranchResource_basic(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	projectResourceName := "supabase_project.test"
	resourceName := "supabase_branch.test"
	projectName := acctest.RandomName()
	gitBranch := testAccGitBranch("develop")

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
	gitBranch := testAccGitBranch("develop")
	updatedGitBranch := testAccGitBranch("feature")

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables: testAccBranchLiveVariables(organizationID, projectName, gitBranch, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("git_branch"), knownvalue.StringExact(gitBranch)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("persistent"), knownvalue.Bool(false)),
				},
			},
			// Update git_branch
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables: testAccBranchLiveVariables(organizationID, projectName, updatedGitBranch, false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("git_branch"), knownvalue.StringExact(updatedGitBranch)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("persistent"), knownvalue.Bool(false)),
				},
			},
			// Update persistent
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables: testAccBranchLiveVariables(organizationID, projectName, updatedGitBranch, true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("git_branch"), knownvalue.StringExact(updatedGitBranch)),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("persistent"), knownvalue.Bool(true)),
				},
			},
			// ImportState testing
			{
				ConfigDirectory:   config.StaticDirectory("test-fixtures/Branch/basic/"),
				ConfigVariables:   testAccBranchLiveVariables(organizationID, projectName, updatedGitBranch, true),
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
	vars := testAccBranchLiveVariables(organizationID, acctest.RandomName(), testAccGitBranch("develop"), false)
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
					client, err := acctest.Client()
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
					if want := map[string]any{"branch_name": "develop", "git_branch": "develop", "region": "us-east-1"}; !maps.Equal(body, want) {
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

			r := newTestBranchResource(t, client)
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
			// So is parent_project_ref, which a refresh can't recover. Without it, an untainted branch is replaced.
			var parent types.String
			resp.Diagnostics.Append(resp.State.GetAttribute(t.Context(), path.Root("parent_project_ref"), &parent)...)
			if parent.ValueString() != testProjectRef {
				t.Errorf("parent_project_ref = %q, want %q", parent.ValueString(), testProjectRef)
			}
			// And region, for the same reason.
			var region types.String
			resp.Diagnostics.Append(resp.State.GetAttribute(t.Context(), path.Root("region"), &region)...)
			if region.ValueString() != "us-east-1" {
				t.Errorf("region = %q, want %q", region.ValueString(), "us-east-1")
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

func TestBranchResource_CreateRetriesFailedInsert(t *testing.T) {
	t.Parallel()

	const insertFailed = `{"message":"Failed to insert preview branch"}`
	tests := map[string]struct {
		// createResponses are the status and body of successive POSTs that fail; the POST after them succeeds.
		createResponses []string
		// createTimeout sets timeouts.create when not empty.
		createTimeout string
		// listDelay delays the response to the branch list, which comes before the create.
		listDelay time.Duration
		// maxDuration, when set, is the longest Create may take.
		maxDuration time.Duration
		// wantCreates is the exact number of create requests, and minCreates the least, when set.
		wantCreates int
		minCreates  int
		// noCreate means the create request must not be sent at all.
		noCreate bool
		wantErr  string
	}{
		"succeeds after the API fails to insert the branch": {
			createResponses: []string{insertFailed, insertFailed},
			wantCreates:     3,
		},
		"does not retry another conflict": {
			createResponses: []string{`{"message":"Branch already exists"}`},
			wantCreates:     1,
			wantErr:         `unable to create branch, got status 409: {"message":"Branch already exists"}`,
		},
		"stops retrying at timeouts.create": {
			createResponses: slices.Repeat([]string{insertFailed}, 100),
			createTimeout:   "2s",
			minCreates:      2,
			wantErr:         "unable to create branch, got status 409: " + insertFailed,
		},
		"fails naming the create when the branch list uses up timeouts.create": {
			createTimeout: "1s",
			listDelay:     1500 * time.Millisecond,
			noCreate:      true,
			wantErr:       "unable to create branch, timeouts.create ran out before the create request could be sent",
		},
		"retries use only what is left of timeouts.create": {
			createResponses: slices.Repeat([]string{insertFailed}, 100),
			createTimeout:   "2s",
			listDelay:       1500 * time.Millisecond,
			// Retrying for the full timeout after the branch list would take about 3.5s.
			maxDuration: 3 * time.Second,
			wantErr:     "unable to create branch, got status 409: " + insertFailed,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var mu sync.Mutex
			creates := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == branchesApiPath:
					time.Sleep(tc.listDelay)
					fmt.Fprintf(w, `[{"id":"%s","name":"main","is_default":true,"parent_project_ref":"%s","project_ref":"%s"}]`,
						testThirdPartyAuthUUID, testProjectRef, testProjectRef)
				case r.Method == http.MethodPost && r.URL.Path == branchesApiPath:
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode POST body: %v", err)
					}
					if want := map[string]any{"branch_name": "develop", "git_branch": "develop", "region": "us-east-1"}; !maps.Equal(body, want) {
						t.Errorf("POST body = %v, want %v", body, want)
					}
					creates++
					if creates <= len(tc.createResponses) {
						w.WriteHeader(http.StatusConflict)
						_, _ = w.Write([]byte(tc.createResponses[creates-1]))
						return
					}
					w.WriteHeader(http.StatusCreated)
					fmt.Fprintf(w, `{"id":"%s","name":"develop","git_branch":"develop","parent_project_ref":"%s","project_ref":"%s","persistent":false}`,
						testBranchUUID, testProjectRef, testBranchRef)
				case r.Method == http.MethodGet && r.URL.Path == branchApiPath:
					fmt.Fprintf(w, `{"ref":"%s","db_host":"db.%s.supabase.co","db_port":5432,"db_user":"postgres","db_pass":"secret","jwt_secret":"jwt","postgres_version":"supabase-postgres-17.6.1.000","status":"%s"}`,
						testBranchRef, testBranchRef, api.BranchDetailResponseStatusACTIVEHEALTHY)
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

			r := newTestBranchResource(t, client)
			s := testResourceSchema(t, r)
			req := fwresource.CreateRequest{
				Plan: tfsdk.Plan{Schema: s, Raw: testBranchPlanValue(t, s, tc.createTimeout)},
			}
			resp := new(fwresource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)}})
			start := time.Now()
			r.Create(t.Context(), req, resp)
			if elapsed := time.Since(start); tc.maxDuration > 0 && elapsed > tc.maxDuration {
				t.Errorf("Create took %s, want at most %s", elapsed, tc.maxDuration)
			}

			if tc.wantErr != "" {
				if !resp.Diagnostics.HasError() {
					t.Fatalf("expected error containing %q", tc.wantErr)
				}
				if got := resp.Diagnostics.Errors()[0].Detail(); !strings.Contains(got, tc.wantErr) {
					t.Errorf("error = %q, want it to contain %q", got, tc.wantErr)
				}
			} else if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}

			mu.Lock()
			defer mu.Unlock()
			if tc.wantCreates > 0 && creates != tc.wantCreates {
				t.Errorf("create requests = %d, want %d", creates, tc.wantCreates)
			}
			if tc.noCreate && creates != 0 {
				t.Errorf("create requests = %d, want none", creates)
			}
			if creates < tc.minCreates {
				t.Errorf("create requests = %d, want at least %d", creates, tc.minCreates)
			}
		})
	}
}

// testBranchPlanValue builds a plan for a branch on git branch "develop" in us-east-1, with timeouts.create set when
// createTimeout is not empty.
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
	values["region"] = tftypes.NewValue(tftypes.String, "us-east-1")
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

func TestBranchResource_UpdateKeepsPlannedValues(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == branchApiPath:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode PATCH body: %v", err)
			}
			if want := map[string]any{"branch_name": "feature", "git_branch": "feature", "persistent": false}; !maps.Equal(body, want) {
				t.Errorf("PATCH body = %v, want %v", body, want)
			}
			// The response differs from the plan, so copying any of it over the planned values shows up below.
			fmt.Fprintf(w, `{"id":"%s","name":"other","git_branch":"other","parent_project_ref":"%s","project_ref":"%s","persistent":true}`,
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

	wantDB, diags := types.ObjectValueFrom(t.Context(), BranchDatabaseModel{}.AttributeTypes(), BranchDatabaseModel{
		Id:        types.StringValue(testBranchRef),
		Host:      types.StringValue("db." + testBranchRef + ".supabase.co"),
		Port:      types.Int64Value(5432),
		User:      types.StringValue("postgres"),
		Password:  types.StringValue("secret"),
		JwtSecret: types.StringValue("jwt"),
		Version:   types.StringValue("supabase-postgres-17.6.1.000"),
		Status:    types.StringValue(string(api.BranchDetailResponseStatusACTIVEHEALTHY)),
	})
	if diags.HasError() {
		t.Fatalf("building database object: %v", diags)
	}

	// Terraform fails the apply if a planned value changes, so nothing from the response replaces one. A null
	// parent_project_ref is planned when ignore_changes keeps it from a state that doesn't have it.
	plan := BranchResourceModel{
		Id:               types.StringValue(testBranchUUID),
		ParentProjectRef: types.StringNull(),
		GitBranch:        types.StringValue("feature"),
		Persistent:       types.BoolValue(false),
		Database:         wantDB,
	}

	diags = updateBranch(t.Context(), &plan, client)
	if diags.HasError() {
		t.Fatalf("unexpected error: %v", diags)
	}
	if !plan.Database.Equal(wantDB) {
		t.Errorf("database = %s, want unchanged %s", plan.Database, wantDB)
	}
	if got := plan.GitBranch.ValueString(); got != "feature" {
		t.Errorf("git_branch = %q, want the planned %q", got, "feature")
	}
	if !plan.Persistent.Equal(types.BoolValue(false)) {
		t.Errorf("persistent = %s, want the planned false", plan.Persistent)
	}
	if !plan.ParentProjectRef.IsNull() {
		t.Errorf("parent_project_ref = %s, want the planned null", plan.ParentProjectRef)
	}
}

// An imported branch has no region in state, because no API call returns it, so setting region in the configuration must
// not replace the branch and delete its database.
func TestAccBranchResource_importedWithRegion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		branch := fmt.Sprintf(`{"id":"%s","name":"develop","git_branch":"develop","parent_project_ref":"%s","project_ref":"%s","persistent":false}`,
			testBranchUUID, testProjectRef, testBranchRef)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == branchesApiPath:
			fmt.Fprintf(w, "[%s]", branch)
		case r.Method == http.MethodGet && r.URL.Path == branchApiPath:
			fmt.Fprintf(w, `{"ref":"%s","db_host":"db.example.com","db_port":5432,"postgres_version":"17","status":"ACTIVE_HEALTHY"}`, testBranchRef)
		case r.Method == http.MethodPost && r.URL.Path == branchesApiPath:
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, branch)
		case r.Method == http.MethodPatch && r.URL.Path == branchApiPath:
			fmt.Fprint(w, branch)
		case r.Method == http.MethodDelete && r.URL.Path == branchApiPath:
			fmt.Fprint(w, `{"message":"ok"}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)

	config := func(region string) string {
		return providerConfigForEndpoint(server.URL) + fmt.Sprintf(`
resource "supabase_branch" "test" {
  parent_project_ref = %q
  git_branch         = "develop"
  region             = %q
}
`, testProjectRef, region)
	}
	expectAction := func(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction("supabase_branch.test", action),
		}}
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:             config("us-east-1"),
				ResourceName:       "supabase_branch.test",
				ImportState:        true,
				ImportStateId:      testProjectRef + "/" + testBranchUUID,
				ImportStatePersist: true,
			},
			{
				Config:           config("us-east-1"),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionUpdate),
			},
			// Once the region is in state, changing it replaces the branch as before.
			{
				Config:           config("us-west-1"),
				ConfigPlanChecks: expectAction(plancheck.ResourceActionDestroyBeforeCreate),
			},
		},
	})
}

// Plans the embedded documentation examples, so a broken example fails the tests
// before it reaches the docs. Planning new resources makes no API calls.
func TestAccBranchResource_example(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config:             offlineProviderConfig + examples.BranchResourceConfig + "\n" + examples.BranchResourcePersistentConfig,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// newTestBranchResource builds the branch resource with its constructor, so it has its default timeouts, and points it
// at client.
func newTestBranchResource(t *testing.T, client *api.ClientWithResponses) *branchResource {
	t.Helper()
	r, ok := NewBranchResource().(*branchResource)
	if !ok {
		t.Fatalf("NewBranchResource returned %T, want *branchResource", NewBranchResource())
	}
	r.SetClient(client)
	return r
}
