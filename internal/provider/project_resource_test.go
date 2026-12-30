package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/examples"
	"github.com/supabase/terraform-provider-supabase/internal/acctest"
	"github.com/supabase/terraform-provider-supabase/internal/testhttp"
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

				// database_password is not returned by the API
				ImportStateVerifyIgnore: []string{"database_password"},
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

				// database_password is not returned by the API
				ImportStateVerifyIgnore: []string{"database_password"},
			},
		},
	})
}

func TestProjectResource_forceDestroy(t *testing.T) {
	t.Parallel()

	const (
		notReady = `{"message":"Project not ready for deletion"}`
		pausing  = `{"message":"Project abc is pausing and is not ready for deletion"}`
		noPerm   = `{"message":"Missing required permission(s): project_admin_write:delete"}`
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
			timeout:      "1200ms",
			deletes:      []reply{{http.StatusBadRequest, notReady}},
			repeatLast:   true,
			wantErr:      "Project not ready for deletion",
		},
		"missing permission is retried": {
			deletes:     []reply{{http.StatusForbidden, noPerm}, {http.StatusForbidden, noPerm}, {http.StatusOK, `{}`}},
			wantDeletes: 3,
		},
		"missing permission is retried with force_destroy": {
			forceDestroy: true,
			deletes:      []reply{{http.StatusForbidden, noPerm}, {http.StatusOK, `{}`}},
			wantDeletes:  2,
		},
		"gone after missing permission": {
			deletes:     []reply{{http.StatusForbidden, noPerm}, {http.StatusNotFound, `{}`}},
			wantDeletes: 2,
		},
		"other forbidden error is not retried": {
			deletes:     []reply{{http.StatusForbidden, `{"message":"Forbidden"}`}},
			wantDeletes: 1,
			wantErr:     "got status 403",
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

			r := newTestProjectResource(t, client)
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

func TestProjectResource_readForceDestroy(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		prior types.Bool
		want  types.Bool
	}{
		// An imported project, or one saved before force_destroy was added.
		"null becomes the default": {
			prior: types.BoolNull(),
			want:  types.BoolValue(false),
		},
		"true is kept": {
			prior: types.BoolValue(true),
			want:  types.BoolValue(true),
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodGet && r.URL.Path == projectApiPath:
					_, _ = fmt.Fprintf(w, `{"id":%q,"name":"foo","organization_id":"continued-brown-smelt","region":"us-east-1"}`, testProjectRef)
				case r.Method == http.MethodGet && r.URL.Path == apiKeysApiPath+"/legacy":
					_, _ = w.Write([]byte(`{"enabled":false}`))
				case r.Method == http.MethodGet && r.URL.Path == billingApiPath:
					_, _ = w.Write([]byte(`{"selected_addons":[],"available_addons":[]}`))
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

			r := newTestProjectResource(t, client)
			s := testResourceSchema(t, r)
			state := tfsdk.State{Schema: s, Raw: testObjectValue(t, s, map[string]string{"id": testProjectRef})}
			if diags := state.SetAttribute(t.Context(), path.Root("force_destroy"), tc.prior); diags.HasError() {
				t.Fatalf("setting force_destroy: %v", diags)
			}

			resp := &fwresource.ReadResponse{State: state}
			r.Read(t.Context(), fwresource.ReadRequest{State: state}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}

			var got types.Bool
			if diags := resp.State.GetAttribute(t.Context(), path.Root("force_destroy"), &got); diags.HasError() {
				t.Fatalf("reading force_destroy: %v", diags)
			}
			if !got.Equal(tc.want) {
				t.Errorf("force_destroy in state = %s, want %s", got, tc.want)
			}
		})
	}
}

// The API never returns the password, so this test can't check what was sent.
// TestProjectResource_updatePassword and TestCreateProject_password check that.
func TestAccProjectResource_writeOnlyPassword(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_project.test"
	rName := acctest.RandomName()
	fixture := config.StaticDirectory("test-fixtures/Project/writeonly/")
	inline := func(password string) config.Variables {
		return config.Variables{
			"name":              config.StringVariable(rName),
			"organization_id":   config.StringVariable(organizationID),
			"database_password": config.StringVariable(password),
		}
	}
	writeOnly := func(password string, version int) config.Variables {
		return config.Variables{
			"name":                         config.StringVariable(rName),
			"organization_id":              config.StringVariable(organizationID),
			"database_password_wo":         config.StringVariable(password),
			"database_password_wo_version": config.IntegerVariable(version),
		}
	}
	expectAction := func(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{
			PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(resourceName, action)},
		}
	}
	expectPasswords := func(password, version knownvalue.Check) []statecheck.StateCheck {
		return []statecheck.StateCheck{
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("id"), knownvalue.NotNull()),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("name"), knownvalue.StringExact(rName)),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database_password"), password),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database_password_wo"), knownvalue.Null()),
			statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database_password_wo_version"), version),
		}
	}

	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		// Write-only attributes were introduced in Terraform 1.11.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			// Create with the write-only password.
			{
				ConfigDirectory:   fixture,
				ConfigVariables:   writeOnly("barbazwo1", 1),
				ConfigPlanChecks:  expectAction(plancheck.ResourceActionCreate),
				ConfigStateChecks: expectPasswords(knownvalue.Null(), knownvalue.Int64Exact(1)),
			},
			{
				ConfigDirectory:   fixture,
				ConfigVariables:   writeOnly("barbazwo1", 1),
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					// The API doesn't return the password, so its version counter can't be imported.
					"database_password_wo_version",
				},
			},
			// Bumping the version rotates the password in place.
			{
				ConfigDirectory:   fixture,
				ConfigVariables:   writeOnly("barbazwo2", 2),
				ConfigPlanChecks:  expectAction(plancheck.ResourceActionUpdate),
				ConfigStateChecks: expectPasswords(knownvalue.Null(), knownvalue.Int64Exact(2)),
			},
			{
				// Changing the write-only value without bumping the version must not rotate.
				ConfigDirectory: fixture,
				ConfigVariables: writeOnly("barbazwo-changed", 2),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: expectPasswords(knownvalue.Null(), knownvalue.Int64Exact(2)),
			},
			// Write-only to inline.
			{
				ConfigDirectory:   fixture,
				ConfigVariables:   inline("barbazinline"),
				ConfigPlanChecks:  expectAction(plancheck.ResourceActionUpdate),
				ConfigStateChecks: expectPasswords(knownvalue.StringExact("barbazinline"), knownvalue.Null()),
			},
			// Inline to write-only.
			{
				ConfigDirectory:   fixture,
				ConfigVariables:   writeOnly("barbazwo3", 3),
				ConfigPlanChecks:  expectAction(plancheck.ResourceActionUpdate),
				ConfigStateChecks: expectPasswords(knownvalue.Null(), knownvalue.Int64Exact(3)),
			},
		},
	})
}

func TestAccProjectResource_upgradeToWriteOnly(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resourceName := "supabase_project.test"
	rName := acctest.RandomName()
	// v1.11.1 has no write-only attributes, so this configuration is inline-only.
	released := fmt.Sprintf(`
resource "supabase_project" "test" {
  organization_id   = %q
  name              = %q
  database_password = "foo-bar-baz"
  region            = "us-east-1"
  instance_size     = "micro"
}
`, organizationID, rName)
	writeOnly := config.Variables{
		"name":                         config.StringVariable(rName),
		"organization_id":              config.StringVariable(organizationID),
		"database_password_wo":         config.StringVariable("barbazwo"),
		"database_password_wo_version": config.IntegerVariable(1),
	}
	fixture := config.StaticDirectory("test-fixtures/Project/writeonly/")

	resource.ParallelTest(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				// The latest release before write-only support. Update the pin only if a
				// newer release still lacks `database_password_wo`.
				ExternalProviders: map[string]resource.ExternalProvider{
					"supabase": {Source: "supabase/supabase", VersionConstraint: "1.11.1"},
				},
				Config: released,
			},
			{
				// State written by the release must load and move to write-only in place.
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
				ConfigDirectory:          fixture,
				ConfigVariables:          writeOnly,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database_password"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database_password_wo_version"), knownvalue.Int64Exact(1)),
				},
			},
			{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
				ConfigDirectory:          fixture,
				ConfigVariables:          writeOnly,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

// Plans the embedded documentation examples, so a broken example fails the tests
// before it reaches the docs. Planning new resources makes no API calls.
func TestAccProjectResource_example(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		// The write-only example needs Terraform 1.11.
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_11_0),
		},
		Steps: []resource.TestStep{
			{
				Config: offlineProviderConfig + examples.ProjectResourceConfig + "\n" + examples.ProjectResourceWriteOnlyConfig,
				ConfigVariables: config.Variables{
					"database_password": config.StringVariable("barbazwo"),
				},
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// projectPasswords holds the password attributes of a project config, plan or state.
// Empty strings and a zero version are null.
type projectPasswords struct {
	password  string
	writeOnly string
	version   int64
}

// projectPasswordsValue returns a project value for schema s with the given password attributes.
func projectPasswordsValue(t *testing.T, s schema.Schema, p projectPasswords) tftypes.Value {
	t.Helper()
	attrs := map[string]string{
		"id":              testProjectRef,
		"name":            "foo",
		"organization_id": "continued-brown-smelt",
		"region":          "us-east-1",
	}
	if p.password != "" {
		attrs["database_password"] = p.password
	}
	if p.writeOnly != "" {
		attrs["database_password_wo"] = p.writeOnly
	}
	raw := testObjectValue(t, s, attrs)
	if p.version == 0 {
		return raw
	}
	vals := map[string]tftypes.Value{}
	if err := raw.As(&vals); err != nil {
		t.Fatal(err)
	}
	vals["database_password_wo_version"] = tftypes.NewValue(tftypes.Number, p.version)
	return tftypes.NewValue(raw.Type(), vals)
}

func TestProjectResource_updatePassword(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		prior   projectPasswords
		config  projectPasswords
		plan    *projectPasswords // Planned values; nil means config without the write-only value.
		replies []testhttp.Reply  // Responses to successive PATCH calls; empty means no PATCH is expected.

		wantSent    string // Password in the PATCH body.
		wantVersion int64  // database_password_wo_version in the returned state; 0 means null.
		wantErr     string // Substring of the error; empty means no error.
	}{
		"version bump sends the write-only password": {
			prior:       projectPasswords{version: 1},
			config:      projectPasswords{writeOnly: "rotated", version: 2},
			replies:     []testhttp.Reply{{Status: http.StatusOK, Body: `{"message":"ok"}`}},
			wantSent:    "rotated",
			wantVersion: 2,
		},
		"write-only value changed without a version bump sends nothing": {
			prior:       projectPasswords{version: 1},
			config:      projectPasswords{writeOnly: "changed", version: 1},
			wantVersion: 1,
		},
		"failed rotation keeps the old version": {
			prior:       projectPasswords{version: 1},
			config:      projectPasswords{writeOnly: "rotated", version: 2},
			replies:     []testhttp.Reply{{Status: http.StatusForbidden, Body: `{"message":"rotation denied"}`}},
			wantSent:    "rotated",
			wantVersion: 1,
			wantErr:     `got status 403: {"message":"rotation denied"}`,
		},
		"dropped database connection is retried": {
			prior:  projectPasswords{version: 1},
			config: projectPasswords{writeOnly: "rotated", version: 2},
			replies: []testhttp.Reply{
				{Status: http.StatusInternalServerError, Body: `{"message":"Failed to update password: Connection terminated unexpectedly"}`},
				{Status: http.StatusOK, Body: `{"message":"ok"}`},
			},
			wantSent:    "rotated",
			wantVersion: 2,
		},
		"inline to write-only sends the write-only password": {
			prior:       projectPasswords{password: "inline"},
			config:      projectPasswords{writeOnly: "write-only", version: 1},
			replies:     []testhttp.Reply{{Status: http.StatusOK, Body: `{"message":"ok"}`}},
			wantSent:    "write-only",
			wantVersion: 1,
		},
		// With ignore_changes = [database_password], Terraform keeps the prior inline
		// password in the plan while the config holds only the write-only value.
		"inline to write-only with ignore_changes sends the write-only password": {
			prior:       projectPasswords{password: "inline"},
			config:      projectPasswords{writeOnly: "newpass", version: 1},
			plan:        &projectPasswords{password: "inline", version: 1},
			replies:     []testhttp.Reply{{Status: http.StatusOK, Body: `{"message":"ok"}`}},
			wantSent:    "newpass",
			wantVersion: 1,
		},
		"write-only to inline sends the inline password": {
			prior:    projectPasswords{version: 1},
			config:   projectPasswords{password: "inline"},
			replies:  []testhttp.Reply{{Status: http.StatusOK, Body: `{"message":"ok"}`}},
			wantSent: "inline",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var mu sync.Mutex
			var sent []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if len(sent) >= len(tc.replies) || r.Method != http.MethodPatch || r.URL.Path != dbPasswordApiPath {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode PATCH body: %v", err)
				}
				if want := map[string]any{"password": tc.wantSent}; !maps.Equal(body, want) {
					t.Errorf("PATCH body = %v, want %v", body, want)
				}
				reply := tc.replies[len(sent)]
				sent = append(sent, fmt.Sprint(body["password"]))
				reply.Write(w)
			}))
			defer server.Close()

			client, err := api.NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}

			r := newTestProjectResource(t, client)
			s := testResourceSchema(t, r)
			planned := tc.config
			planned.writeOnly = "" // The framework nulls write-only attributes in the plan.
			if tc.plan != nil {
				planned = *tc.plan
			}
			prior := tfsdk.State{Schema: s, Raw: projectPasswordsValue(t, s, tc.prior)}
			req := fwresource.UpdateRequest{
				Config: tfsdk.Config{Schema: s, Raw: projectPasswordsValue(t, s, tc.config)},
				Plan:   tfsdk.Plan{Schema: s, Raw: projectPasswordsValue(t, s, planned)},
				State:  prior,
			}
			// The framework starts the response from the prior state and keeps it when Update fails.
			resp := &fwresource.UpdateResponse{State: prior}
			r.Update(t.Context(), req, resp)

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
			if len(sent) != len(tc.replies) {
				t.Errorf("PATCH calls = %d, want %d", len(sent), len(tc.replies))
			}

			var version types.Int64
			resp.Diagnostics.Append(resp.State.GetAttribute(t.Context(), path.Root("database_password_wo_version"), &version)...)
			want := types.Int64Null()
			if tc.wantVersion != 0 {
				want = types.Int64Value(tc.wantVersion)
			}
			if !version.Equal(want) {
				t.Errorf("database_password_wo_version in state = %s, want %s", version, want)
			}
		})
	}
}

func TestProjectResource_createPassword(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		config projectPasswords
		want   string // db_pass in the POST body.
	}{
		"inline": {
			config: projectPasswords{password: "inline"},
			want:   "inline",
		},
		"write-only": {
			config: projectPasswords{writeOnly: "write-only", version: 1},
			want:   "write-only",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var mu sync.Mutex
			var sent []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == http.MethodPost && r.URL.Path == projectsApiPath:
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode POST body: %v", err)
					}
					sent = append(sent, fmt.Sprint(body["db_pass"]))
					w.WriteHeader(http.StatusCreated)
					_, _ = fmt.Fprintf(w, `{"id":%q,"name":"foo"}`, testProjectRef)
				case r.Method == http.MethodGet && r.URL.Path == projectApiPath:
					_, _ = fmt.Fprintf(w, `{"id":%q,"name":"foo","organization_id":"continued-brown-smelt","region":"us-east-1","status":"ACTIVE_HEALTHY"}`, testProjectRef)
				case r.Method == http.MethodGet && r.URL.Path == apiKeysApiPath+"/legacy":
					_, _ = w.Write([]byte(`{"enabled":false}`))
				case r.Method == http.MethodGet && r.URL.Path == billingApiPath:
					_, _ = w.Write([]byte(`{"selected_addons":[],"available_addons":[]}`))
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

			r := newTestProjectResource(t, client)
			s := testResourceSchema(t, r)
			planned := tc.config
			planned.writeOnly = "" // The framework nulls write-only attributes in the plan.
			plan := projectPasswordsValue(t, s, planned)
			req := fwresource.CreateRequest{
				Config: tfsdk.Config{Schema: s, Raw: projectPasswordsValue(t, s, tc.config)},
				Plan:   tfsdk.Plan{Schema: s, Raw: plan},
			}
			resp := &fwresource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(plan.Type(), nil)}}
			r.Create(t.Context(), req, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}

			mu.Lock()
			defer mu.Unlock()
			if want := []string{tc.want}; !slices.Equal(sent, want) {
				t.Errorf("db_pass sent = %q, want %q", sent, want)
			}
		})
	}
}

func TestResolveDatabasePassword(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		config, plan projectPasswords
		want         string
	}{
		"inline": {
			config: projectPasswords{password: "inline"},
			plan:   projectPasswords{password: "inline"},
			want:   "inline",
		},
		"write-only": {
			config: projectPasswords{writeOnly: "write-only", version: 1},
			plan:   projectPasswords{version: 1},
			want:   "write-only",
		},
		// With ignore_changes = [database_password], Terraform keeps the prior inline
		// password in the plan while the config holds only the write-only value.
		"write-only with the inline value retained in the plan": {
			config: projectPasswords{writeOnly: "write-only", version: 1},
			plan:   projectPasswords{password: "inline", version: 1},
			want:   "write-only",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := testResourceSchema(t, newTestProjectResource(t, nil))
			var data ProjectResourceModel
			if diags := (tfsdk.Plan{Schema: s, Raw: projectPasswordsValue(t, s, tc.plan)}).Get(t.Context(), &data); diags.HasError() {
				t.Fatal(diags)
			}
			cfg := tfsdk.Config{Schema: s, Raw: projectPasswordsValue(t, s, tc.config)}

			got, diags := resolveDatabasePassword(t.Context(), cfg, &data)
			if diags.HasError() {
				t.Fatalf("unexpected error: %v", diags)
			}
			if got != tc.want {
				t.Errorf("password = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDatabasePasswordChanged(t *testing.T) {
	t.Parallel()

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
		// Only the counter triggers a rotation, as the attribute docs say.
		name: "write-only value changed, version unchanged",
		plan: ProjectResourceModel{
			DatabasePasswordWo:        types.StringValue("b"),
			DatabasePasswordWoVersion: types.Int64Value(1),
		},
		state: ProjectResourceModel{
			DatabasePasswordWo:        types.StringValue("a"),
			DatabasePasswordWoVersion: types.Int64Value(1),
		},
		want: false,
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
			t.Parallel()
			if got := databasePasswordChanged(&tt.plan, &tt.state); got != tt.want {
				t.Errorf("databasePasswordChanged() = %v, want %v", got, tt.want)
			}
		})
	}
}

// New projects start with the legacy API keys disabled, and the API rejects disabling keys that are
// already disabled. Creating a project with legacy_api_keys_enabled = false would fail at apply
// time after the project exists, so the plan rejects it instead.
func TestProjectResource_modifyPlanLegacyAPIKeys(t *testing.T) {
	t.Parallel()

	type value = tftypes.Value
	boolValue := func(b *bool) value {
		if b == nil {
			return tftypes.NewValue(tftypes.Bool, nil)
		}
		return tftypes.NewValue(tftypes.Bool, *b)
	}
	ptr := func(b bool) *bool { return &b }

	tests := map[string]struct {
		config  value
		create  bool // No prior state.
		destroy bool // No planned state.
		wantErr bool
	}{
		"create with false":   {config: boolValue(ptr(false)), create: true, wantErr: true},
		"create with true":    {config: boolValue(ptr(true)), create: true},
		"create when not set": {config: boolValue(nil), create: true},
		"create with unknown": {config: tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue), create: true},
		// The change is only a problem for a new project: an existing project can have its keys
		// disabled, and a project already in state can be left at false.
		"update to false": {config: boolValue(ptr(false))},
		"destroy":         {config: boolValue(ptr(false)), destroy: true},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r := newTestProjectResource(t, nil)
			s := testResourceSchema(t, r)
			base := testObjectValue(t, s, map[string]string{"id": testProjectRef, "name": "foo"})
			withLegacy := func(v value) value {
				vals := map[string]value{}
				if err := base.As(&vals); err != nil {
					t.Fatal(err)
				}
				vals["legacy_api_keys_enabled"] = v
				return tftypes.NewValue(base.Type(), vals)
			}
			null := tftypes.NewValue(base.Type(), nil)

			req := fwresource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: s, Raw: withLegacy(tc.config)},
				Plan:   tfsdk.Plan{Schema: s, Raw: withLegacy(tc.config)},
				State:  tfsdk.State{Schema: s, Raw: base},
			}
			if tc.create {
				req.State.Raw = null
			}
			if tc.destroy {
				req.Plan.Raw = null
			}
			resp := &fwresource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(t.Context(), req, resp)

			if got := resp.Diagnostics.HasError(); got != tc.wantErr {
				t.Fatalf("error = %v, want error %t", resp.Diagnostics, tc.wantErr)
			}
			if tc.wantErr {
				if got := resp.Diagnostics.Errors()[0]; !strings.Contains(got.Detail(), "legacy_api_keys_enabled") {
					t.Errorf("error detail = %q, want it to name legacy_api_keys_enabled", got.Detail())
				}
			}
		})
	}
}

// newTestProjectResource builds the resource through its constructor, which sets the default timeouts, and points it
// at client.
func newTestProjectResource(t *testing.T, client *api.ClientWithResponses) *projectResource {
	t.Helper()
	r, ok := NewProjectResource().(*projectResource)
	if !ok {
		t.Fatalf("NewProjectResource returned %T, want *projectResource", NewProjectResource())
	}
	r.SetClient(client)
	return r
}
