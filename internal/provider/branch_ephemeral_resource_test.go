package provider

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/supabase/terraform-provider-supabase/examples"
	"github.com/supabase/terraform-provider-supabase/internal/acctest"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

func TestAccBranchEphemeralResource_basic(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}

	resource.ParallelTest(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_10_0),
		},
		Steps: []resource.TestStep{
			{
				// The testing framework treats the fixture's provider "echo" block as providers set on the step,
				// and rejects a step that also inherits providers from the TestCase, so the factories go here.
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesWithEcho,
				ConfigDirectory:          config.StaticDirectory("test-fixtures/Branch/ephemeral_basic/"),
				ConfigVariables:          testAccBranchLiveVariables(organizationID, acctest.RandomName(), testAccGitBranch("develop"), false),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.CompareValuePairs(
						testAccBranchEchoName, tfjsonpath.New("data").AtMapKey("id"),
						testAccBranchEphemeralBranchName, tfjsonpath.New("id"),
						compare.ValuesSame(),
					),
					// The ephemeral resource returns the same details the branch resource stores in state.
					testAccCompareBranchDatabase("project_ref", "id"),
					testAccCompareBranchDatabase("host", "host"),
					testAccCompareBranchDatabase("port", "port"),
					testAccCompareBranchDatabase("user", "user"),
					testAccCompareBranchDatabase("password", "password"),
					testAccCompareBranchDatabase("jwt_secret", "jwt_secret"),
					testAccCompareBranchDatabase("version", "version"),
					statecheck.ExpectKnownValue(testAccBranchEchoName, tfjsonpath.New("data").AtMapKey("password"), knownvalue.StringRegexp(regexp.MustCompile(`.+`))),
					statecheck.ExpectKnownValue(testAccBranchEchoName, tfjsonpath.New("data").AtMapKey("jwt_secret"), knownvalue.StringRegexp(regexp.MustCompile(`.+`))),
					statecheck.ExpectKnownValue(testAccBranchEchoName, tfjsonpath.New("data").AtMapKey("status"),
						knownvalue.StringExact(string(api.BranchDetailResponseOutputStatusACTIVEHEALTHY))),
				},
			},
		},
	})
}

const (
	// testAccBranchEchoName is the echo resource that holds the ephemeral resource's values in
	// test-fixtures/Branch/ephemeral_basic.
	testAccBranchEchoName = "echo.test"
	// testAccBranchEphemeralBranchName is the branch the fixture's ephemeral resource reads.
	testAccBranchEphemeralBranchName = "supabase_branch.test"
)

// testAccCompareBranchDatabase checks that attribute of the ephemeral resource, as echoed into the fixture's echo
// resource, equals database.<databaseAttribute> of the fixture's branch resource.
func testAccCompareBranchDatabase(attribute, databaseAttribute string) statecheck.StateCheck {
	return statecheck.CompareValuePairs(
		testAccBranchEchoName, tfjsonpath.New("data").AtMapKey(attribute),
		testAccBranchEphemeralBranchName, tfjsonpath.New("database").AtMapKey(databaseAttribute),
		compare.ValuesSame(),
	)
}

// Plans the embedded documentation example. The branch it reads is created in the same configuration, so its id is
// unknown at plan time and Terraform doesn't open the ephemeral resource: planning makes no API calls.
func TestAccBranchEphemeralResource_example(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_10_0),
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config:             offlineProviderConfig + examples.BranchEphemeralResourceConfig,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestBranchEphemeralResource_SchemaMarksSecretsSensitive(t *testing.T) {
	t.Parallel()

	s := testEphemeralResourceSchema(t, NewBranchEphemeralResource())
	for name, attribute := range s.Attributes {
		want := name == "password" || name == "jwt_secret"
		if got := attribute.IsSensitive(); got != want {
			t.Errorf("%s: Sensitive = %t, want %t", name, got, want)
		}
	}
}

func TestBranchEphemeralResource_Open(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		status      int
		contentType string
		body        string
		want        BranchEphemeralResourceModel
		wantError   string
	}{
		"all details": {
			status: http.StatusOK,
			body: fmt.Sprintf(`{"ref":"%s","db_host":"db.%s.supabase.co","db_port":5432,"db_user":"postgres",`+
				`"db_pass":"secret-password","jwt_secret":"secret-jwt","postgres_engine":"15","postgres_version":"15.8.1",`+
				`"release_channel":"ga","status":"ACTIVE_HEALTHY"}`, testBranchRef, testBranchRef),
			want: BranchEphemeralResourceModel{
				Id:         types.StringValue(testBranchUUID),
				ProjectRef: types.StringValue(testBranchRef),
				Host:       types.StringValue("db." + testBranchRef + ".supabase.co"),
				Port:       types.Int64Value(5432),
				User:       types.StringValue("postgres"),
				Password:   types.StringValue("secret-password"),
				JwtSecret:  types.StringValue("secret-jwt"),
				Version:    types.StringValue("15.8.1"),
				Status:     types.StringValue("ACTIVE_HEALTHY"),
			},
		},
		"no credentials": {
			status: http.StatusOK,
			body: fmt.Sprintf(`{"ref":"%s","db_host":"db.%s.supabase.co","db_port":5432,"postgres_engine":"15",`+
				`"postgres_version":"15.8.1","release_channel":"ga","status":"COMING_UP"}`, testBranchRef, testBranchRef),
			want: BranchEphemeralResourceModel{
				Id:         types.StringValue(testBranchUUID),
				ProjectRef: types.StringValue(testBranchRef),
				Host:       types.StringValue("db." + testBranchRef + ".supabase.co"),
				Port:       types.Int64Value(5432),
				User:       types.StringNull(),
				Password:   types.StringNull(),
				JwtSecret:  types.StringNull(),
				Version:    types.StringValue("15.8.1"),
				Status:     types.StringValue("COMING_UP"),
			},
		},
		"not found": {
			status:    http.StatusNotFound,
			body:      `{"message":"Branch not found"}`,
			wantError: fmt.Sprintf("branch %q not found", testBranchUUID),
		},
		"api error": {
			// A 403 is not retried, which keeps the test fast.
			status:    http.StatusForbidden,
			body:      `{"message":"forbidden"}`,
			wantError: "unable to read branch database, got status 403",
		},
		"details without a JSON content type": {
			// The client doesn't decode the body, which holds the credentials, so the error must leave it out.
			status:      http.StatusOK,
			contentType: "text/plain",
			body:        `{"ref":"ref","db_host":"host","db_port":5432,"db_pass":"secret-password","jwt_secret":"secret-jwt"}`,
			wantError:   `unable to read branch database, got status 200 with content type "text/plain"`,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != branchApiPath {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				contentType := tt.contentType
				if contentType == "" {
					contentType = "application/json"
				}
				w.Header().Set("Content-Type", contentType)
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			client, err := api.NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}

			r := newTestBranchEphemeralResource(t, client)
			s := testEphemeralResourceSchema(t, r)
			raw := testObjectValue(t, s, map[string]string{"id": testBranchUUID})
			resp := &ephemeral.OpenResponse{Result: tfsdk.EphemeralResultData{Schema: s, Raw: raw}}
			r.Open(t.Context(), ephemeral.OpenRequest{Config: tfsdk.Config{Schema: s, Raw: raw}}, resp)

			if tt.wantError != "" {
				if !resp.Diagnostics.HasError() {
					t.Fatalf("expected an error containing %q", tt.wantError)
				}
				got := resp.Diagnostics.Errors()[0].Detail()
				if !strings.Contains(got, tt.wantError) {
					t.Errorf("error = %q, want it to contain %q", got, tt.wantError)
				}
				for _, secret := range []string{"secret-password", "secret-jwt"} {
					if strings.Contains(got, secret) {
						t.Errorf("error = %q, must not contain %q", got, secret)
					}
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}
			var got BranchEphemeralResourceModel
			if diags := resp.Result.Get(t.Context(), &got); diags.HasError() {
				t.Fatalf("reading result: %v", diags)
			}
			if got != tt.want {
				t.Errorf("result = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// newTestBranchEphemeralResource builds the branch ephemeral resource with its constructor and points it at client.
func newTestBranchEphemeralResource(t *testing.T, client *api.ClientWithResponses) *branchEphemeralResource {
	t.Helper()
	r, ok := NewBranchEphemeralResource().(*branchEphemeralResource)
	if !ok {
		t.Fatalf("NewBranchEphemeralResource returned %T, want *branchEphemeralResource", NewBranchEphemeralResource())
	}
	r.SetClient(client)
	return r
}
