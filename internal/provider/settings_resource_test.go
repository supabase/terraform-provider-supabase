package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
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
	"github.com/oapi-codegen/nullable"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/supabase/cli/pkg/api"
	"gopkg.in/h2non/gock.v1"

	"github.com/supabase/terraform-provider-supabase/internal/acctest"
	"github.com/supabase/terraform-provider-supabase/internal/jsonvalue"
	"github.com/supabase/terraform-provider-supabase/internal/testhttp"
)

var allServicesHealthy = []api.V1ServiceHealthResponse{
	{Name: api.V1ServiceHealthResponseNameAuth, Status: api.ACTIVEHEALTHY, Healthy: true},
	{Name: api.V1ServiceHealthResponseNameDb, Status: api.ACTIVEHEALTHY, Healthy: true},
	{Name: api.V1ServiceHealthResponseNameDbPostgresUser, Status: api.ACTIVEHEALTHY, Healthy: true},
	{Name: api.V1ServiceHealthResponseNamePgBouncer, Status: api.ACTIVEHEALTHY, Healthy: true},
	{Name: api.V1ServiceHealthResponseNamePooler, Status: api.ACTIVEHEALTHY, Healthy: true},
	{Name: api.V1ServiceHealthResponseNameRealtime, Status: api.ACTIVEHEALTHY, Healthy: true},
	{Name: api.V1ServiceHealthResponseNameRest, Status: api.ACTIVEHEALTHY, Healthy: true},
	{Name: api.V1ServiceHealthResponseNameStorage, Status: api.ACTIVEHEALTHY, Healthy: true},
}

// jsonSubsetCheck is a knownvalue.Check for JSON-encoded string attributes. It
// passes when every expected key is present with an equal value, ignoring any
// extra keys the API returns.
type jsonSubsetCheck struct {
	expected map[string]any
}

func (c jsonSubsetCheck) CheckValue(other any) error {
	raw, ok := other.(string)
	if !ok {
		return fmt.Errorf("expected string value for jsonSubsetCheck, got %T", other)
	}
	return checkJSONSubset(raw, c.expected)
}

func (c jsonSubsetCheck) String() string {
	b, _ := json.Marshal(c.expected)
	return string(b)
}

func checkJSONSubset(raw string, expected map[string]any) error {
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		return fmt.Errorf("unable to parse %q as JSON: %w", raw, err)
	}
	for key, want := range expected {
		// Round-trip the expected value so numbers compare as float64, like decoded JSON.
		b, _ := json.Marshal(want)
		var wantNorm any
		_ = json.Unmarshal(b, &wantNorm)
		if !reflect.DeepEqual(got[key], wantNorm) {
			return fmt.Errorf("%s: got %v, want %v", key, got[key], wantNorm)
		}
	}
	return nil
}

func testAccSettingsLiveVariables(organizationID, projectName string, settings map[string]map[string]any) config.Variables {
	vars := testAccSettingsVariables(settings)
	vars["organization_id"] = config.StringVariable(organizationID)
	vars["project_name"] = config.StringVariable(projectName)
	return vars
}

// testAccSettingsProjectVariables are the variables of the existing_project fixture.
func testAccSettingsProjectVariables(projectRef string, settings map[string]map[string]any) config.Variables {
	vars := testAccSettingsVariables(settings)
	vars["project_ref"] = config.StringVariable(projectRef)
	return vars
}

func testAccSettingsVariables(settings map[string]map[string]any) config.Variables {
	vars := config.Variables{}
	for name, values := range settings {
		vars[name] = testAccSettingsObjectVariable(values)
	}
	return vars
}

func testAccSettingsObjectVariable(values map[string]any) config.Variable {
	obj := map[string]config.Variable{}
	for k, v := range values {
		switch v := v.(type) {
		case string:
			obj[k] = config.StringVariable(v)
		case int:
			obj[k] = config.IntegerVariable(v)
		case bool:
			obj[k] = config.BoolVariable(v)
		case []string:
			elems := make([]config.Variable, len(v))
			for i, s := range v {
				elems[i] = config.StringVariable(s)
			}
			obj[k] = config.ListVariable(elems...)
		case map[string]any:
			obj[k] = testAccSettingsObjectVariable(v)
		default:
			panic(fmt.Sprintf("unsupported settings variable type %T", v))
		}
	}
	return config.ObjectVariable(obj)
}

func testAccSettingsImportStateID(projectResource string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		project, ok := s.RootModule().Resources[projectResource]
		if !ok {
			return "", fmt.Errorf("resource %s not found in state", projectResource)
		}
		return project.Primary.ID, nil
	}
}

// TestAccSettingsResource_live runs the live settings tests. basic creates its own project, because it deletes it.
// The others share one project that only they use, because settings are project-wide. A setting one of them leaves
// behind is seen by the next, so a test that needs default settings must create its own project.
//
// The tests run one at a time, as subtests, because they share that project and behaved inconsistently when they ran
// in parallel with each other. The parent test calls t.Parallel(), so the sequence takes one parallel slot and runs
// alongside the other resources' tests rather than before them, as top-level serial tests would. Add new live
// settings tests here.
//
// To run one case, name the subtest: -run 'TestAccSettingsResource_live/ssl'. The old top-level names,
// such as TestAccSettingsResource_ssl, no longer match any test.
func TestAccSettingsResource_live(t *testing.T) {
	organizationID := os.Getenv("ORGANIZATION_ID")
	if organizationID == "" {
		t.Skip("Organization ID not set")
	}
	// The shared project is created outside resource.Test, so skip without TF_ACC the way resource.Test does.
	if os.Getenv(resource.EnvTfAcc) == "" {
		t.Skipf("Acceptance tests skipped unless env '%s' set", resource.EnvTfAcc)
	}
	t.Parallel()

	t.Run("basic", func(t *testing.T) { testAccSettingsResourceBasic(t, organizationID) })

	project := testAccSettingsProject(t, organizationID)
	for _, tc := range []struct {
		name string
		test func(*testing.T, string)
	}{
		{"update", testAccSettingsResourceUpdate},
		{"keptValues", testAccSettingsResourceKeptValues},
		{"apple", testAccSettingsResourceApple},
		{"database", testAccSettingsResourceDatabase},
		{"network", testAccSettingsResourceNetwork},
		// Last, because it reboots the database the others share.
		{"ssl", testAccSettingsResourceSsl},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.test(t, project(t)) })
	}
}

// testAccSettingsProject returns a function that gives the settings subtests their shared project. The first call
// creates it, so running only basic creates none, and it is deleted when parent finishes.
func testAccSettingsProject(parent *testing.T, organizationID string) func(*testing.T) string {
	var once sync.Once
	var ref string
	var err error
	return func(t *testing.T) string {
		t.Helper()
		once.Do(func() {
			ref, err = createSharedProject(parent.Context(), organizationID)
			// A project that never became healthy still has to be deleted.
			if ref == "" {
				return
			}
			parent.Cleanup(func() {
				if err := deleteTestProject(ref); err != nil {
					parent.Errorf("deleting the settings project %s: %v. Run make sweep to delete it.", ref, err)
				}
			})
		})
		if err != nil {
			t.Fatalf("creating the settings project: %v", err)
		}
		return ref
	}
}

func testAccSettingsResourceBasic(t *testing.T, organizationID string) {
	projectResourceName := "supabase_project.test"
	resourceName := "supabase_settings.test"
	projectName := acctest.RandomName()
	var projectRef string

	api := map[string]any{"db_schema": "public,storage", "max_rows": 1000}
	auth := map[string]any{"site_url": "http://localhost:3000", "mailer_otp_exp": 3600}
	database := map[string]any{"statement_timeout": "10s"}
	storage := map[string]any{"fileSizeLimit": 52428800}
	vars := testAccSettingsLiveVariables(organizationID, projectName, map[string]map[string]any{
		"api": api, "auth": auth, "database": database, "storage": storage,
	})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/basic/"),
				ConfigVariables: vars,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				Check: func(s *terraform.State) error {
					rs, ok := s.RootModule().Resources[resourceName]
					if !ok {
						return fmt.Errorf("resource %s not found in state", resourceName)
					}
					projectRef = rs.Primary.ID
					return nil
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.CompareValuePairs(
						resourceName, tfjsonpath.New("id"),
						projectResourceName, tfjsonpath.New("id"),
						compare.ValuesSame(),
					),
					statecheck.CompareValuePairs(
						resourceName, tfjsonpath.New("project_ref"),
						projectResourceName, tfjsonpath.New("id"),
						compare.ValuesSame(),
					),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("api"), jsonSubsetCheck{api}),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("auth"), jsonSubsetCheck{auth}),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database"), jsonSubsetCheck{database}),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("storage"), jsonSubsetCheck{storage}),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("network"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("pooler"), knownvalue.Null()),
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("ssl_enforcement"), knownvalue.Null()),
				},
			},
			// ImportState testing (import reads every config, so verify a subset)
			{
				ConfigDirectory:   config.StaticDirectory("test-fixtures/Settings/basic/"),
				ConfigVariables:   vars,
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateIdFunc: testAccSettingsImportStateID(projectResourceName),
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return errors.New("expected a single resource in the state")
					}
					for attr, expected := range map[string]map[string]any{
						"api": api, "auth": auth, "database": database, "storage": storage,
					} {
						if err := checkJSONSubset(states[0].Attributes[attr], expected); err != nil {
							return fmt.Errorf("%s: %w", attr, err)
						}
					}
					return nil
				},
			},
			// After the project is deleted outside Terraform, Read removes the settings
			// from state, so Terraform plans to create them again with the project.
			{
				PreConfig:       func() { testAccDeleteProject(t, projectRef) },
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/basic/"),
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

// testAccDeleteProject deletes a project outside Terraform and waits until the
// API reports it as gone, so the next refresh sees a 404.
//
// Deletion is asynchronous. While the project is going down, the projects
// endpoint can already return 404 while other endpoints for the project return
// 403. Only once the deletion completes do they all return 404, so this waits
// for a settings endpoint to return 404 as well.
func testAccDeleteProject(t *testing.T, projectRef string) {
	t.Helper()
	client, err := acctest.Client()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.V1DeleteAProjectWithResponse(t.Context(), projectRef)
	if err != nil {
		t.Fatalf("deleting the project outside Terraform: %v", err)
	}
	if resp.StatusCode() != http.StatusOK {
		t.Fatalf("deleting the project outside Terraform: got status %d: %s", resp.StatusCode(), resp.Body)
	}
	const timeout = 10 * time.Minute
	var last string
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(10 * time.Second) {
		projectResp, err := client.V1GetProjectWithResponse(t.Context(), projectRef)
		if err != nil {
			last = fmt.Sprintf("project: %v", err)
			continue
		}
		if projectResp.StatusCode() != http.StatusNotFound {
			last = fmt.Sprintf("project: status %d", projectResp.StatusCode())
			continue
		}
		configResp, err := client.V1GetPostgresConfigWithResponse(t.Context(), projectRef)
		if err != nil {
			last = fmt.Sprintf("postgres config: %v", err)
			continue
		}
		if configResp.StatusCode() == http.StatusNotFound {
			return
		}
		last = fmt.Sprintf("postgres config: status %d", configResp.StatusCode())
	}
	t.Fatalf("project %s was not fully deleted %s after the delete request, last check got %s", projectRef, timeout, last)
}

func testAccSettingsResourceUpdate(t *testing.T, projectRef string) {
	resourceName := "supabase_settings.test"

	api := map[string]any{"db_schema": "public,storage", "max_rows": 1000}
	auth := map[string]any{"site_url": "http://localhost:3000", "mailer_otp_exp": 3600}
	database := map[string]any{"statement_timeout": "10s"}
	storage := map[string]any{"fileSizeLimit": 52428800}

	updatedAPI := map[string]any{"db_schema": "public", "max_rows": 500}
	updatedAuth := map[string]any{"site_url": "http://localhost:4000", "mailer_otp_exp": 1800}
	updatedDatabase := map[string]any{"statement_timeout": "20s"}
	// purgeCache is on by default, so turning it off shows that the setting reaches the API.
	updatedStorage := map[string]any{
		"fileSizeLimit": 41943040,
		"features":      map[string]any{"purgeCache": map[string]any{"enabled": false}},
	}

	update := func(settings map[string]map[string]any, checks ...statecheck.StateCheck) resource.TestStep {
		return resource.TestStep{
			ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
			ConfigVariables: testAccSettingsProjectVariables(projectRef, settings),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
				},
			},
			ConfigStateChecks: checks,
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Create
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: testAccSettingsProjectVariables(projectRef, map[string]map[string]any{
					"api": api, "auth": auth, "database": database, "storage": storage,
				}),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
			},
			// Update api
			update(map[string]map[string]any{
				"api": updatedAPI, "auth": auth, "database": database, "storage": storage,
			},
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("api"), jsonSubsetCheck{updatedAPI}),
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("auth"), jsonSubsetCheck{auth}),
			),
			// Update auth
			update(map[string]map[string]any{
				"api": updatedAPI, "auth": updatedAuth, "database": database, "storage": storage,
			},
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("auth"), jsonSubsetCheck{updatedAuth}),
			),
			// Update database
			update(map[string]map[string]any{
				"api": updatedAPI, "auth": updatedAuth, "database": updatedDatabase, "storage": storage,
			},
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database"), jsonSubsetCheck{updatedDatabase}),
			),
			// Update storage
			update(map[string]map[string]any{
				"api": updatedAPI, "auth": updatedAuth, "database": updatedDatabase, "storage": updatedStorage,
			},
				statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("storage"), jsonSubsetCheck{updatedStorage}),
			),
		},
	})
}

// hashedAuthSecrets are the auth secrets the API returns as hashes, apart from smtp_pass and the hook secrets.
var hashedAuthSecrets = []string{
	"external_apple_secret",
	"external_azure_secret",
	"external_bitbucket_secret",
	"external_discord_secret",
	"external_facebook_secret",
	"external_figma_secret",
	"external_github_secret",
	"external_gitlab_secret",
	"external_google_secret",
	"external_kakao_secret",
	"external_keycloak_secret",
	"external_linkedin_oidc_secret",
	"external_notion_secret",
	"external_slack_secret",
	"external_slack_oidc_secret",
	"external_spotify_secret",
	"external_twitch_secret",
	"external_twitter_secret",
	"external_workos_secret",
	"external_x_secret",
	"external_zoom_secret",
	"security_captcha_secret",
	"nimbus_oauth_client_secret",
	"sms_messagebird_access_key",
	"sms_textlocal_api_key",
	"sms_twilio_auth_token",
	"sms_twilio_verify_auth_token",
	"sms_vonage_api_key",
	"sms_vonage_api_secret",
}

// hookAuthSecrets are the auth hook secrets, which the API accepts only in the Standard Webhooks format.
var hookAuthSecrets = []string{
	"hook_after_user_created_secrets",
	"hook_before_user_created_secrets",
	"hook_custom_access_token_secrets",
	"hook_mfa_verification_attempt_secrets",
	"hook_password_verification_attempt_secrets",
	"hook_send_email_secrets",
	"hook_send_sms_secrets",
}

// testAccSettingsResourceKeptValues covers auth values the API returns differently from how they were sent, where state
// must keep the configured value.
func testAccSettingsResourceKeptValues(t *testing.T, projectRef string) {
	resourceName := "supabase_settings.test"
	auth := map[string]any{
		"smtp_admin_email": "admin@example.com",
		"smtp_host":        "smtp.example.com",
		"smtp_port":        "587",
		"smtp_user":        "smtp-user",
		"smtp_pass":        "secret_password_123",
		"smtp_sender_name": "Test",
		// The API removes all whitespace from the list.
		"uri_allow_list": "https://a.example.com, https://b.example.com,\n\thttps://c.example.com\n",
		// The API trims URLs and client IDs.
		"site_url":                  "https://example.com\n",
		"saml_external_url":         " https://saml.example.com ",
		"external_github_client_id": "github-client\n",
		"external_keycloak_url":     " https://keycloak.example.com ",
		"hook_send_email_uri":       "https://hooks.example.com/email\n",
		// The API adds the additional client IDs to the client ID.
		"external_google_client_id":             "one.apps",
		"external_google_additional_client_ids": "two.apps, three.apps",
		// The API normalizes these lists and names.
		"sessions_tags":            "a,b,",
		"webauthn_rp_display_name": " Example ",
		"webauthn_rp_id":           " Example.com ",
		"webauthn_rp_origins":      "https://Example.com:443/, https://b.example.com",
	}
	// Each secret gets its own value, so one copied into the wrong field shows up too.
	for _, field := range hashedAuthSecrets {
		auth[field] = field + "_value"
	}
	for i, field := range hookAuthSecrets {
		key := fmt.Sprintf("test-only-hook-secret-%07d", i)
		auth[field] = "v1,whsec_" + base64.StdEncoding.EncodeToString([]byte(key))
	}
	vars := testAccSettingsProjectVariables(projectRef, map[string]map[string]any{"auth": auth})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// The API returns secrets as hashes and rewrites some values; state must keep what was configured.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: vars,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("auth"), jsonSubsetCheck{auth}),
				},
			},
			// A refresh must not show drift from either.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: vars,
				PlanOnly:        true,
			},
		},
	})
}

func testAccSettingsResourceApple(t *testing.T, projectRef string) {
	resourceName := "supabase_settings.test"
	auth := map[string]any{
		"site_url":                             "http://localhost:3000",
		"external_apple_enabled":               true,
		"external_apple_client_id":             "com.example.service",
		"external_apple_additional_client_ids": "com.example.ios, com.example.macos",
		"external_apple_email_optional":        false,
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// An empty value is saved, and the API keeps returning it after later updates.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: testAccSettingsProjectVariables(projectRef, map[string]map[string]any{"auth": {
					"external_apple_client_id":             "com.example.service",
					"external_apple_additional_client_ids": "",
				}}),
			},
			// The API merges additional client ids into client_id; state must keep them separate.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: testAccSettingsProjectVariables(projectRef, map[string]map[string]any{"auth": auth}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("auth"), jsonSubsetCheck{auth}),
				},
			},
		},
	})
}

func testAccSettingsResourceDatabase(t *testing.T, projectRef string) {
	resourceName := "supabase_settings.test"
	database := map[string]any{
		"log_connections":    true,
		"log_disconnections": true,
		"statement_timeout":  "10s",
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Every configured parameter is sent to the API and read back
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: testAccSettingsProjectVariables(projectRef, map[string]map[string]any{"database": database}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("database"), jsonSubsetCheck{database}),
				},
			},
		},
	})
}

func testAccSettingsResourceSsl(t *testing.T, projectRef string) {
	resourceName := "supabase_settings.test"
	withSSL := func(enabled bool) config.Variables {
		vars := testAccSettingsProjectVariables(projectRef, nil)
		vars["ssl_enforcement"] = config.BoolVariable(enabled)
		return vars
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Enable (reboots the database, so the provider waits for services to recover)
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: withSSL(true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionCreate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("ssl_enforcement"), knownvalue.Bool(true)),
				},
			},
			// A plan-only refresh must stay empty
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: withSSL(true),
				PlanOnly:        true,
			},
			// Disable
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: withSSL(false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(resourceName, plancheck.ResourceActionUpdate),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("ssl_enforcement"), knownvalue.Bool(false)),
				},
			},
		},
	})
}

func testAccSettingsResourceNetwork(t *testing.T, projectRef string) {
	resourceName := "supabase_settings.test"
	empty := map[string]any{"restrictions": []string{}}
	mixed := map[string]any{"restrictions": []string{"2001:db8::/48", "203.0.113.1/32"}}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			// Empty restrictions must stay [] rather than drifting to null.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: testAccSettingsProjectVariables(projectRef, map[string]map[string]any{"network": empty}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("network"), knownvalue.StringExact(`{"restrictions":[]}`)),
				},
			},
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: testAccSettingsProjectVariables(projectRef, map[string]map[string]any{"network": empty}),
				PlanOnly:        true,
			},
			// IPv6 before IPv4 must preserve the configured order across refreshes.
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: testAccSettingsProjectVariables(projectRef, map[string]map[string]any{"network": mixed}),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(resourceName, tfjsonpath.New("network"), knownvalue.StringExact(`{"restrictions":["2001:db8::/48","203.0.113.1/32"]}`)),
				},
			},
			{
				ConfigDirectory: config.StaticDirectory("test-fixtures/Settings/existing_project/"),
				ConfigVariables: testAccSettingsProjectVariables(projectRef, map[string]map[string]any{"network": mixed}),
				PlanOnly:        true,
			},
		},
	})
}

func TestAccSettingsResource_IgnoreChanges(t *testing.T) {
	defer gock.OffAll()

	gock.New(defaultApiEndpoint).
		Get(projectApiPath).
		Reply(http.StatusOK).
		JSON(api.V1ProjectWithDatabaseResponse{
			Id:     testProjectRef,
			Status: api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY,
		})
	gock.New(defaultApiEndpoint).
		Get(postgrestApiPath).
		Reply(http.StatusOK).
		JSON(api.V1PostgrestConfigResponse{DbSchema: "public,storage,graphql_public"})
	gock.New(defaultApiEndpoint).
		Get(healthApiPath).
		Reply(http.StatusOK).
		JSON(allServicesHealthy)
	gock.New(defaultApiEndpoint).
		Get(dbConfigApiPath).
		Reply(http.StatusOK).
		JSON(api.PostgresConfigResponse{})
	gock.New(defaultApiEndpoint).
		Get(networkRestrictionsApiPath).
		Reply(http.StatusOK).
		JSON(api.NetworkRestrictionsResponse{
			Config: api.NetworkRestrictionsRequest{
				DbAllowedCidrs: new([]string{"203.0.113.1/32"}),
			},
		})
	gock.New(defaultApiEndpoint).
		Post(networkRestrictionsApiPath).
		Reply(http.StatusCreated).
		JSON(api.NetworkRestrictionsResponse{
			Config: api.NetworkRestrictionsRequest{
				DbAllowedCidrs: new([]string{"203.0.113.1/32"}),
			},
		})
	gock.New(defaultApiEndpoint).
		Get(postgrestApiPath).
		Reply(http.StatusOK).
		JSON(api.V1PostgrestConfigResponse{})
	gock.New(defaultApiEndpoint).
		Get(authConfigApiPath).
		Reply(http.StatusOK).
		JSON(api.AuthConfigResponse{
			SiteUrl:           nullable.NewNullableWithValue("http://localhost:3000"),
			MailerOtpExp:      3600,
			MfaPhoneOtpLength: 6,
			SmsOtpLength:      6,
			SmtpAdminEmail:    nullable.NewNullNullable[openapi_types.Email](),
		})
	gock.New(defaultApiEndpoint).
		Patch(authConfigApiPath).
		Reply(http.StatusOK).
		JSON(api.AuthConfigResponse{
			SiteUrl:           nullable.NewNullableWithValue("http://localhost:3000"),
			MailerOtpExp:      3600,
			MfaPhoneOtpLength: 6,
			SmsOtpLength:      6,
			SmtpAdminEmail:    nullable.NewNullNullable[openapi_types.Email](),
		})
	gock.New(defaultApiEndpoint).
		Get(networkRestrictionsApiPath).
		Reply(http.StatusOK).
		JSON(api.NetworkRestrictionsResponse{
			Config: api.NetworkRestrictionsRequest{
				DbAllowedCidrs: new([]string{"203.0.113.1/32"}),
			},
		})
	gock.New(defaultApiEndpoint).
		Get(authConfigApiPath).
		Reply(http.StatusOK).
		JSON(api.AuthConfigResponse{
			SiteUrl:           nullable.NewNullableWithValue("http://localhost:3000"),
			MailerOtpExp:      3600,
			MfaPhoneOtpLength: 6,
			SmsOtpLength:      6,
			SmtpAdminEmail:    nullable.NewNullNullable[openapi_types.Email](),
		})
	gock.New(defaultApiEndpoint).
		Get(projectApiPath).
		Reply(http.StatusOK).
		JSON(api.V1ProjectWithDatabaseResponse{
			Id:     testProjectRef,
			Status: api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY,
		})
	gock.New(defaultApiEndpoint).
		Get(postgrestApiPath).
		Reply(http.StatusOK).
		JSON(api.V1PostgrestConfigResponse{DbSchema: "public,storage,graphql_public"})
	gock.New(defaultApiEndpoint).
		Get(healthApiPath).
		Reply(http.StatusOK).
		JSON(allServicesHealthy)
	gock.New(defaultApiEndpoint).
		Post(networkRestrictionsApiPath).
		Reply(http.StatusCreated).
		JSON(api.NetworkRestrictionsResponse{
			Config: api.NetworkRestrictionsRequest{
				DbAllowedCidrs: new([]string{"203.0.113.1/32", "198.51.100.1/32"}),
			},
		})
	gock.New(defaultApiEndpoint).
		Get(networkRestrictionsApiPath).
		Reply(http.StatusOK).
		JSON(api.NetworkRestrictionsResponse{
			Config: api.NetworkRestrictionsRequest{
				DbAllowedCidrs: new([]string{"203.0.113.1/32", "198.51.100.1/32"}),
			},
		})
	gock.New(defaultApiEndpoint).
		Get(authConfigApiPath).
		Reply(http.StatusOK).
		JSON(api.AuthConfigResponse{
			SiteUrl:           nullable.NewNullableWithValue("http://localhost:3000"),
			MailerOtpExp:      3600,
			MfaPhoneOtpLength: 6,
			SmsOtpLength:      6,
			SmtpAdminEmail:    nullable.NewNullNullable[openapi_types.Email](),
		})
	for range 5 {
		gock.New(defaultApiEndpoint).
			Get(networkRestrictionsApiPath).
			Reply(http.StatusOK).
			JSON(api.NetworkRestrictionsResponse{
				Config: api.NetworkRestrictionsRequest{
					DbAllowedCidrs: new([]string{"203.0.113.1/32", "198.51.100.1/32"}),
				},
			})
		gock.New(defaultApiEndpoint).
			Get(authConfigApiPath).
			Reply(http.StatusOK).
			JSON(api.AuthConfigResponse{
				SiteUrl:           nullable.NewNullableWithValue("http://localhost:3000"),
				MailerOtpExp:      3600,
				MfaPhoneOtpLength: 6,
				SmsOtpLength:      6,
				SmtpAdminEmail:    nullable.NewNullNullable[openapi_types.Email](),
			})
	}

	authPatchCalled := false
	gock.New(defaultApiEndpoint).
		Patch(authConfigApiPath).
		AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			authPatchCalled = true
			return true, nil
		}).
		Reply(http.StatusBadRequest).
		JSON(map[string]any{
			"message": "Should not be called",
		})

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "supabase_settings" "test" {
  project_ref = "%s"

  network = jsonencode({
    restrictions = ["203.0.113.1/32"]
  })

  auth = jsonencode({
    site_url = "http://localhost:3000"
  })

  lifecycle {
    ignore_changes = [auth]
  }
}
`, testProjectRef),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("supabase_settings.test", "id", testProjectRef),
				),
			},
			{
				Config: fmt.Sprintf(`
resource "supabase_settings" "test" {
  project_ref = "%s"

  network = jsonencode({
    restrictions = ["203.0.113.1/32", "198.51.100.1/32"]
  })

  auth = jsonencode({
    site_url = "http://localhost:3000"
  })

  lifecycle {
    ignore_changes = [auth]
  }
}
`, testProjectRef),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("supabase_settings.test", "id", testProjectRef),
					func(s *terraform.State) error {
						if authPatchCalled {
							return fmt.Errorf("auth PATCH was called despite lifecycle.ignore_changes")
						}
						return nil
					},
				),
			},
		},
	})
}

func TestParseConfigNestedOmitempty(t *testing.T) {
	userConfig := `{
		"fileSizeLimit": 52428800,
		"features": {
			"icebergCatalog": {"enabled": true},
			"imageTransformation": {"enabled": true},
			"s3Protocol": {"enabled": false}
		}
	}`
	apiResponse := api.StorageConfigResponse{
		FileSizeLimit: 52428800,
		Features: struct {
			IcebergCatalog struct {
				Enabled       bool `json:"enabled"`
				MaxCatalogs   int  `json:"maxCatalogs"`
				MaxNamespaces int  `json:"maxNamespaces"`
				MaxTables     int  `json:"maxTables"`
			} `json:"icebergCatalog"`
			ImageTransformation struct {
				Enabled bool `json:"enabled"`
			} `json:"imageTransformation"`
			PurgeCache struct {
				Enabled bool `json:"enabled"`
			} `json:"purgeCache"`
			S3Protocol struct {
				Enabled bool `json:"enabled"`
			} `json:"s3Protocol"`
			VectorBuckets struct {
				Enabled    bool `json:"enabled"`
				MaxBuckets int  `json:"maxBuckets"`
				MaxIndexes int  `json:"maxIndexes"`
			} `json:"vectorBuckets"`
		}{
			IcebergCatalog: struct {
				Enabled       bool `json:"enabled"`
				MaxCatalogs   int  `json:"maxCatalogs"`
				MaxNamespaces int  `json:"maxNamespaces"`
				MaxTables     int  `json:"maxTables"`
			}{Enabled: true, MaxCatalogs: 0, MaxNamespaces: 0, MaxTables: 0},
			ImageTransformation: struct {
				Enabled bool `json:"enabled"`
			}{Enabled: true},
			S3Protocol: struct {
				Enabled bool `json:"enabled"`
			}{Enabled: false},
			VectorBuckets: struct {
				Enabled    bool `json:"enabled"`
				MaxBuckets int  `json:"maxBuckets"`
				MaxIndexes int  `json:"maxIndexes"`
			}{Enabled: false, MaxBuckets: 0, MaxIndexes: 0},
		},
	}

	field := jsontypes.NewNormalizedValue(userConfig)
	result, err := parseConfig(field, apiResponse)
	if err != nil {
		t.Fatalf("parseConfig failed: %v", err)
	}

	var resultMap map[string]any
	if err := json.Unmarshal([]byte(result.ValueString()), &resultMap); err != nil {
		t.Fatalf("failed to unmarshal result: %v", err)
	}

	features, ok := resultMap["features"].(map[string]any)
	if !ok {
		t.Fatalf("expected features in result, got %v", resultMap)
	}

	iceberg, exists := features["icebergCatalog"]
	if !exists {
		t.Fatalf("expected icebergCatalog to be preserved, got %v", features)
	}
	icebergMap, ok := iceberg.(map[string]any)
	if !ok {
		t.Fatalf("expected icebergCatalog to be a map, got %T", iceberg)
	}
	if icebergMap["enabled"] != true {
		t.Errorf("expected icebergCatalog.enabled to be true, got %v", icebergMap["enabled"])
	}
}

func TestParseConfigNullablePreservesUserValue(t *testing.T) {
	userConfig := `{
		"site_url": "http://localhost:3000",
		"external_apple_additional_client_ids": "com.example.app"
	}`

	apiResponse := api.AuthConfigResponse{
		SiteUrl:                          nullable.NewNullableWithValue("http://localhost:3000"),
		ExternalAppleAdditionalClientIds: nullable.NewNullNullable[string](),
	}

	field := jsontypes.NewNormalizedValue(userConfig)
	result, err := parseConfig(field, apiResponse)
	if err != nil {
		t.Fatalf("parseConfig failed: %v", err)
	}

	var resultMap map[string]any
	if err := json.Unmarshal([]byte(result.ValueString()), &resultMap); err != nil {
		t.Fatalf("failed to unmarshal result: %v", err)
	}

	if resultMap["site_url"] != "http://localhost:3000" {
		t.Errorf("expected site_url to be 'http://localhost:3000', got %v", resultMap["site_url"])
	}

	// external_apple_additional_client_ids should preserve the user's value
	// because the API returned null for it
	if resultMap["external_apple_additional_client_ids"] != "com.example.app" {
		t.Errorf("expected external_apple_additional_client_ids to be preserved as 'com.example.app', got %v",
			resultMap["external_apple_additional_client_ids"])
	}
}

// Every postgres parameter in the plan must reach the API, including ones the
// generated API client does not know about such as log_connections. The old
// typed decoding silently dropped them, so the apply succeeded while the API
// replaced the config without them.
func TestAccSettingsResource_DatabaseRejectsNull(t *testing.T) {
	defer gock.OffAll()

	gock.New(defaultApiEndpoint).
		Get(projectApiPath).
		Reply(http.StatusOK).
		JSON(api.V1ProjectWithDatabaseResponse{
			Id:     testProjectRef,
			Status: api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY,
		})
	mockServicesActiveHealth()
	putCalled := false
	gock.New(defaultApiEndpoint).
		Put(dbConfigApiPath).
		AddMatcher(func(*http.Request, *gock.Request) (bool, error) {
			putCalled = true
			return true, nil
		}).
		Reply(http.StatusBadRequest)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "supabase_settings" "test" {
  project_ref = %q
  database    = jsonencode(null)
}
`, testProjectRef),
				ExpectError: regexp.MustCompile(`must be a JSON object`),
			},
		},
	})
	if putCalled {
		t.Error("database PUT was called with a null document")
	}
}

func TestDecodeDatabaseConfig(t *testing.T) {
	if _, err := decodeDatabaseConfig(http.StatusBadRequest, []byte(`{"message":"bad request"}`)); err == nil {
		t.Error("expected an error for a non-200 status")
	}
	// A null body would otherwise null out every managed key in state.
	if _, err := decodeDatabaseConfig(http.StatusOK, []byte(`null`)); err == nil {
		t.Error("expected an error for a null body")
	}
	config, err := decodeDatabaseConfig(http.StatusOK, []byte(`{"log_connections":true}`))
	if err != nil {
		t.Fatalf("decodeDatabaseConfig failed: %v", err)
	}
	if config["log_connections"] != true {
		t.Errorf("expected log_connections to be true, got %v", config["log_connections"])
	}
}

func TestParseConfigGenericResponse(t *testing.T) {
	userConfig := `{
		"log_connections": true,
		"log_disconnections": true,
		"statement_timeout": "10s",
		"restart_database": true
	}`
	apiResponse := map[string]any{
		"log_connections":   false,
		"statement_timeout": "10s",
		"max_connections":   float64(100),
	}

	result, err := parseConfig(jsontypes.NewNormalizedValue(userConfig), apiResponse)
	if err != nil {
		t.Fatalf("parseConfig failed: %v", err)
	}

	var resultMap map[string]any
	if err := json.Unmarshal([]byte(result.ValueString()), &resultMap); err != nil {
		t.Fatalf("failed to unmarshal result: %v", err)
	}

	expected := map[string]any{
		// Refreshed from the API so out-of-band changes show up as drift.
		"log_connections": false,
		// Removed out-of-band: becomes null rather than keeping the stale value.
		"log_disconnections": nil,
		"statement_timeout":  "10s",
		// Request-only flag the API never echoes back: preserved from the plan.
		"restart_database": true,
		// Keys not managed in the plan are ignored.
	}
	if !reflect.DeepEqual(resultMap, expected) {
		t.Errorf("expected %v, got %v", expected, resultMap)
	}
}

func TestParseConfigGenericResponseWithoutState(t *testing.T) {
	apiResponse := map[string]any{
		"log_connections": true,
		"work_mem":        nil,
	}

	result, err := parseConfig(jsontypes.NewNormalizedNull(), apiResponse)
	if err != nil {
		t.Fatalf("parseConfig failed: %v", err)
	}

	var resultMap map[string]any
	if err := json.Unmarshal([]byte(result.ValueString()), &resultMap); err != nil {
		t.Fatalf("failed to unmarshal result: %v", err)
	}

	expected := map[string]any{"log_connections": true}
	if !reflect.DeepEqual(resultMap, expected) {
		t.Errorf("expected %v, got %v", expected, resultMap)
	}
}

var sslEnforcementEnabled = fmt.Sprintf(`
resource "supabase_settings" "test" {
  project_ref     = %q
  ssl_enforcement = true
}
`, testProjectRef)

func sslEnforcementResponse(applied, database bool) api.SslEnforcementResponse {
	resp := api.SslEnforcementResponse{AppliedSuccessfully: applied}
	resp.CurrentConfig.Database = database
	return resp
}

// Verify the PUT body sends the expected boolean.
func matchSslPutBody(database bool) gock.MatchFunc {
	return func(req *http.Request, _ *gock.Request) (bool, error) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return false, err
		}
		req.Body = io.NopCloser(bytes.NewBuffer(body))
		var payload api.SslEnforcementRequest
		if err := json.Unmarshal(body, &payload); err != nil {
			return false, err
		}
		return payload.RequestedConfig.Database == database, nil
	}
}

// Mock the PostgREST config check and services health check.
func mockServicesActiveHealth() {
	gock.New(defaultApiEndpoint).
		Get(postgrestApiPath).
		Reply(http.StatusOK).
		JSON(api.V1PostgrestConfigResponse{DbSchema: "public,storage,graphql_public"})
	gock.New(defaultApiEndpoint).
		Get(healthApiPath).
		Reply(http.StatusOK).
		JSON(allServicesHealthy)
}

func TestAccSettingsResource_SslEnforcementAsyncConvergence(t *testing.T) {
	defer gock.OffAll()

	gock.New(defaultApiEndpoint).
		Get(projectApiPath).
		Reply(http.StatusOK).
		JSON(api.V1ProjectWithDatabaseResponse{
			Id:     testProjectRef,
			Status: api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY,
		})
	mockServicesActiveHealth()

	// PUT returns appliedSuccessfully=false, the reboot is still in progress.
	gock.New(defaultApiEndpoint).
		Put(sslEnforcementApiPath).
		AddMatcher(matchSslPutBody(true)).
		Reply(http.StatusOK).
		JSON(sslEnforcementResponse(false, false))

	// Polling 1st GET: still not applied
	gock.New(defaultApiEndpoint).
		Get(sslEnforcementApiPath).
		Reply(http.StatusOK).
		JSON(sslEnforcementResponse(false, false))

	// Polling 2nd GET: converged
	gock.New(defaultApiEndpoint).
		Get(sslEnforcementApiPath).
		Reply(http.StatusOK).
		JSON(sslEnforcementResponse(true, true))

	// SSL enforcement triggers a database reboot, wait for services to recover.
	mockServicesActiveHealth()

	gock.New(defaultApiEndpoint).
		Get(sslEnforcementApiPath).
		Reply(http.StatusOK).
		JSON(sslEnforcementResponse(true, true))

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: sslEnforcementEnabled,
				Check:  resource.TestCheckResourceAttr("supabase_settings.test", "ssl_enforcement", "true"),
			},
		},
	})
}

func TestAccSettingsResource_SslEnforcementCapabilityGatedImport(t *testing.T) {
	defer gock.OffAll()

	// Create with no ssl_enforcement so the resource enters state.
	gock.New(defaultApiEndpoint).
		Get(projectApiPath).
		Reply(http.StatusOK).
		JSON(api.V1ProjectWithDatabaseResponse{
			Id:     testProjectRef,
			Status: api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY,
		})
	mockServicesActiveHealth()

	// ImportState reads all configs. Return 404 for everything except SSL.
	// The known capability-gated 400 keeps ssl_enforcement empty.
	gock.New(defaultApiEndpoint).
		Get(dbConfigApiPath).
		Reply(http.StatusNotFound)
	gock.New(defaultApiEndpoint).
		Get(networkRestrictionsApiPath).
		Reply(http.StatusNotFound)
	gock.New(defaultApiEndpoint).
		Get(postgrestApiPath).
		Reply(http.StatusNotFound)
	gock.New(defaultApiEndpoint).
		Get(authConfigApiPath).
		Reply(http.StatusNotFound)
	gock.New(defaultApiEndpoint).
		Get(storageConfigApiPath).
		Reply(http.StatusNotFound)
	gock.New(defaultApiEndpoint).
		Get(sslEnforcementApiPath).
		Reply(http.StatusBadRequest).
		BodyString(`"not allowed to configure SSL enforcements"`)
	// With no settings managed, every refresh and the import check that the
	// project exists. Matching the exact path leaves the mocks above for the
	// project's settings endpoints.
	gock.New(defaultApiEndpoint).
		Get(projectApiPath).
		AddMatcher(func(req *http.Request, _ *gock.Request) (bool, error) {
			return req.URL.Path == projectApiPath, nil
		}).
		Persist().
		Reply(http.StatusOK).
		JSON(api.V1ProjectWithDatabaseResponse{
			Id:     testProjectRef,
			Status: api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY,
		})

	var minimalConfig = fmt.Sprintf(`
resource "supabase_settings" "test" {
  project_ref = %q
}
`, testProjectRef)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: minimalConfig,
				Check:  resource.TestCheckResourceAttr("supabase_settings.test", "id", testProjectRef),
			},
			{
				ResourceName: "supabase_settings.test",
				ImportState:  true,
				ImportStateIdFunc: func(*terraform.State) (string, error) {
					return testProjectRef, nil
				},
				ImportStateCheck: func(is []*terraform.InstanceState) error {
					if len(is) != 1 {
						return errors.New("expected a single resource in the state")
					}
					if v := is[0].Attributes["ssl_enforcement"]; v != "" {
						return fmt.Errorf("ssl_enforcement should be empty for capability-gated project, got %q", v)
					}
					return nil
				},
			},
		},
	})
}

func TestAccSettingsResource_SslEnforcementCapabilityGatedCreate(t *testing.T) {
	defer gock.OffAll()

	gock.New(defaultApiEndpoint).
		Get(projectApiPath).
		Reply(http.StatusOK).
		JSON(api.V1ProjectWithDatabaseResponse{
			Id:     testProjectRef,
			Status: api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY,
		})
	mockServicesActiveHealth()
	gock.New(defaultApiEndpoint).
		Put(sslEnforcementApiPath).
		AddMatcher(matchSslPutBody(true)).
		Reply(http.StatusBadRequest).
		BodyString(`"not allowed to configure SSL enforcements"`)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      sslEnforcementEnabled,
				ExpectError: regexp.MustCompile(`not supported`),
			},
		},
	})
}

func TestAccSettingsResource_SslEnforcement400NonCapability(t *testing.T) {
	defer gock.OffAll()

	// Create first so ssl_enforcement is non-null on the next refresh.
	gock.New(defaultApiEndpoint).
		Get(projectApiPath).
		Reply(http.StatusOK).
		JSON(api.V1ProjectWithDatabaseResponse{
			Id:     testProjectRef,
			Status: api.V1ProjectWithDatabaseResponseStatusACTIVEHEALTHY,
		})
	mockServicesActiveHealth()
	gock.New(defaultApiEndpoint).
		Put(sslEnforcementApiPath).
		AddMatcher(matchSslPutBody(true)).
		Reply(http.StatusOK).
		JSON(sslEnforcementResponse(true, true))
	gock.New(defaultApiEndpoint).
		Get(sslEnforcementApiPath).
		Reply(http.StatusOK).
		JSON(sslEnforcementResponse(true, true))

	// Read returns a non-matching 400 body, the provider must surface a real error.
	gock.New(defaultApiEndpoint).
		Get(sslEnforcementApiPath).
		Reply(http.StatusBadRequest).
		BodyString(`"bad request"`)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: sslEnforcementEnabled,
				Check:  resource.TestCheckResourceAttr("supabase_settings.test", "ssl_enforcement", "true"),
			},
			{
				Config:      sslEnforcementEnabled,
				ExpectError: regexp.MustCompile(`got status 400`),
			},
		},
	})
}

// Read should trust currentConfig.database even while the reboot is still in progress.
func TestAccSettingsResource_BranchRef(t *testing.T) {
	defer gock.OffAll()

	exactBranchProjectPath := func(req *http.Request, _ *gock.Request) (bool, error) {
		return req.URL.Path == branchProjectApiPath, nil
	}
	branchAuthResponse := func(jwtExp int) api.AuthConfigResponse {
		return api.AuthConfigResponse{
			SiteUrl:           nullable.NewNullableWithValue("http://localhost:3000"),
			JwtExp:            nullable.NewNullableWithValue(jwtExp),
			MailerOtpExp:      3600,
			MfaPhoneOtpLength: 6,
			SmsOtpLength:      6,
			SmtpAdminEmail:    nullable.NewNullNullable[openapi_types.Email](),
		}
	}
	branchConfig := func(jwtExp int) string {
		return fmt.Sprintf(`
resource "supabase_settings" "branch" {
  project_ref = "%s"

  auth = jsonencode({
    site_url = "http://localhost:3000"
    jwt_exp  = %d
  })
}
`, testBranchRef, jwtExp)
	}

	// Create and update each wait for the project to become active; branch
	// refs 404 on the projects endpoint and resolve on the branches endpoint.
	for range 2 {
		gock.New(defaultApiEndpoint).
			Get(branchProjectApiPath).
			AddMatcher(exactBranchProjectPath).
			Reply(http.StatusNotFound).
			JSON(map[string]string{"message": "Project not found"})
		gock.New(defaultApiEndpoint).
			Get(branchRefApiPath).
			Reply(http.StatusOK).
			JSON(api.BranchDetailResponse{
				Ref:    testBranchRef,
				Status: api.BranchDetailResponseStatusACTIVEHEALTHY,
			})
		gock.New(defaultApiEndpoint).
			Get(branchPostgrestApiPath).
			Reply(http.StatusOK).
			JSON(api.V1PostgrestConfigResponse{DbSchema: "public,storage,graphql_public"})
		gock.New(defaultApiEndpoint).
			Get(branchHealthApiPath).
			Reply(http.StatusOK).
			JSON(allServicesHealthy)
	}

	// Step 1: create
	gock.New(defaultApiEndpoint).
		Patch(branchAuthConfigApiPath).
		Reply(http.StatusOK).
		JSON(branchAuthResponse(3600))
	for range 2 {
		gock.New(defaultApiEndpoint).
			Get(branchAuthConfigApiPath).
			Reply(http.StatusOK).
			JSON(branchAuthResponse(3600))
	}
	// Step 2: update
	gock.New(defaultApiEndpoint).
		Patch(branchAuthConfigApiPath).
		Reply(http.StatusOK).
		JSON(branchAuthResponse(1800))
	for range 2 {
		gock.New(defaultApiEndpoint).
			Get(branchAuthConfigApiPath).
			Reply(http.StatusOK).
			JSON(branchAuthResponse(1800))
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: branchConfig(3600),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("supabase_settings.branch", "id", testBranchRef),
				),
			},
			{
				Config: branchConfig(1800),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("supabase_settings.branch", "id", testBranchRef),
				),
			},
		},
	})
}

func TestReadOnlyStorageWarning(t *testing.T) {
	if w := readOnlyStorageWarning(jsontypes.NewNormalizedValue(`{"fileSizeLimit":52428800,"features":{"s3Protocol":{"enabled":true}}}`)); w != nil {
		t.Errorf("unexpected warning: %v", w)
	}
	if w := readOnlyStorageWarning(jsontypes.NewNormalizedNull()); w != nil {
		t.Errorf("unexpected warning for null: %v", w)
	}
	if w := readOnlyStorageWarning(jsontypes.NewNormalizedUnknown()); w != nil {
		t.Errorf("unexpected warning for unknown: %v", w)
	}
	w := readOnlyStorageWarning(jsontypes.NewNormalizedValue(`{"fileSizeLimit":52428800,"migrationVersion":"lifecycle-writer-coordination","capabilities":{"list_v2":true,"iceberg_catalog":true,"object_versioning":true}}`))
	if w == nil {
		t.Fatal("expected warning")
	}
	if !strings.Contains(w.Detail(), "capabilities, migrationVersion") {
		t.Errorf("detail missing keys: %s", w.Detail())
	}
}

func TestReadStorageConfigReadOnlyKeys(t *testing.T) {
	// Captured from GET /v1/projects/{ref}/config/storage on staging.
	var apiResponse api.StorageConfigResponse
	const apiPayload = `{"fileSizeLimit":52428800,"features":{"imageTransformation":{"enabled":true},"s3Protocol":{"enabled":true},"purgeCache":{"enabled":true},"icebergCatalog":{"enabled":true,"maxNamespaces":10,"maxTables":10,"maxCatalogs":2},"vectorBuckets":{"enabled":false,"maxBuckets":10,"maxIndexes":5}},"capabilities":{"list_v2":true,"iceberg_catalog":true,"object_versioning":true},"external":{"upstreamTarget":"canary"},"migrationVersion":"lifecycle-writer-coordination"}`
	if err := json.Unmarshal([]byte(apiPayload), &apiResponse); err != nil {
		t.Fatal(err)
	}
	// Import: null state must not pick up read-only keys.
	prev := jsontypes.NewNormalizedNull()
	got, err := parseConfig(prev, apiResponse)
	if err != nil {
		t.Fatal(err)
	}
	got, err = restoreReadOnlyStorageKeys(prev, got)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	if err := json.Unmarshal([]byte(got.ValueString()), &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range readOnlyStorageKeys {
		if _, ok := m[k]; ok {
			t.Errorf("read-only key %q leaked into state", k)
		}
	}
	if m["fileSizeLimit"] != float64(52428800) {
		t.Errorf("fileSizeLimit lost: %v", m)
	}
	// Refresh: a user-set value is kept as planned, others are untouched.
	prev = jsontypes.NewNormalizedValue(`{"fileSizeLimit":52428800,"migrationVersion":"revoke-grants-to-unused-operations"}`)
	got, err = parseConfig(prev, apiResponse)
	if err != nil {
		t.Fatal(err)
	}
	got, err = restoreReadOnlyStorageKeys(prev, got)
	if err != nil {
		t.Fatal(err)
	}
	m = map[string]any{}
	if err := json.Unmarshal([]byte(got.ValueString()), &m); err != nil {
		t.Fatal(err)
	}
	if m["migrationVersion"] != "revoke-grants-to-unused-operations" {
		t.Errorf("migrationVersion = %v, want the planned value", m["migrationVersion"])
	}
	if _, ok := m["databasePoolMode"]; ok {
		t.Error("databasePoolMode should not be in state")
	}
}

// Some projects return databasePoolMode as null (a legacy internal Storage flag).
func TestReadStorageConfigNullDatabasePoolMode(t *testing.T) {
	var apiResponse api.StorageConfigResponse
	const apiPayload = `{"fileSizeLimit":52428800,"features":{"imageTransformation":{"enabled":true},"s3Protocol":{"enabled":true},"icebergCatalog":{"enabled":true,"maxNamespaces":10,"maxTables":10,"maxCatalogs":2},"vectorBuckets":{"enabled":false,"maxBuckets":10,"maxIndexes":5}},"capabilities":{"list_v2":true,"iceberg_catalog":true,"object_versioning":true},"external":{"upstreamTarget":"canary"},"databasePoolMode":null,"migrationVersion":"lifecycle-writer-coordination"}`
	if err := json.Unmarshal([]byte(apiPayload), &apiResponse); err != nil {
		t.Fatal(err)
	}
	for name, prev := range map[string]jsontypes.Normalized{
		"import":       jsontypes.NewNormalizedNull(),
		"refresh":      jsontypes.NewNormalizedValue(`{"fileSizeLimit":52428800}`),
		"user-set-key": jsontypes.NewNormalizedValue(`{"fileSizeLimit":52428800,"databasePoolMode":null}`),
	} {
		got, err := parseConfig(prev, apiResponse)
		if err != nil {
			t.Fatal(err)
		}
		got, err = restoreReadOnlyStorageKeys(prev, got)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		if err := json.Unmarshal([]byte(got.ValueString()), &m); err != nil {
			t.Fatal(err)
		}
		v, ok := m["databasePoolMode"]
		if name == "user-set-key" {
			// A user-set key is preserved exactly as planned.
			if !ok || v != nil {
				t.Errorf("%s: databasePoolMode = %v (present=%v), want preserved null", name, v, ok)
			}
		} else if ok {
			t.Errorf("%s: databasePoolMode leaked into state: %v", name, v)
		}
		for _, k := range []string{"migrationVersion", "capabilities"} {
			if _, ok := m[k]; ok {
				t.Errorf("%s: read-only key %q leaked into state", name, k)
			}
		}
	}
}

func TestServicesForSettings(t *testing.T) {
	block := jsontypes.NewNormalizedValue(`{"a":1}`)
	changed := jsontypes.NewNormalizedValue(`{"a":2}`)
	null := jsontypes.NewNormalizedNull()
	allNull := SettingsResourceModel{
		Database: null, Pooler: null, Network: null, Storage: null, Auth: null, Api: null,
		SslEnforcement: types.BoolNull(),
	}

	withBlocks := func(edit func(*SettingsResourceModel)) SettingsResourceModel {
		m := allNull
		edit(&m)
		return m
	}

	tests := map[string]struct {
		plan  SettingsResourceModel
		state *SettingsResourceModel
		want  []api.V1GetServicesHealthParamsServices
	}{
		"no blocks": {plan: allNull, want: nil},
		"create with api, auth and storage": {
			plan: withBlocks(func(m *SettingsResourceModel) { m.Api, m.Auth, m.Storage = block, block, block }),
			want: []api.V1GetServicesHealthParamsServices{
				api.V1GetServicesHealthParamsServicesRest,
				api.V1GetServicesHealthParamsServicesAuth,
				api.V1GetServicesHealthParamsServicesStorage,
			},
		},
		"database, network and ssl share db": {
			plan: withBlocks(func(m *SettingsResourceModel) {
				m.Database, m.Network, m.SslEnforcement = block, block, types.BoolValue(true)
			}),
			want: []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesDb},
		},
		"update counts only changed blocks": {
			plan:  withBlocks(func(m *SettingsResourceModel) { m.Api, m.Auth = block, changed }),
			state: new(withBlocks(func(m *SettingsResourceModel) { m.Api, m.Auth = block, block })),
			want:  []api.V1GetServicesHealthParamsServices{api.V1GetServicesHealthParamsServicesAuth},
		},
		"pooler is never written": {
			plan: withBlocks(func(m *SettingsResourceModel) { m.Pooler = block }),
			want: nil,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got := servicesForSettings(tc.plan, tc.state)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("servicesForSettings() = %v, want %v", got, tc.want)
			}
		})
	}
}

// settingsReadReply is the canned response for one route of newSettingsReadClient.
type settingsReadReply struct {
	status int
	body   string
}

// newSettingsReadClient serves routes, keyed by "METHOD path". It fails the test on any other request, and on any
// route that was never requested.
func newSettingsReadClient(t *testing.T, routes map[string]settingsReadReply) *api.ClientWithResponses {
	t.Helper()
	var mu sync.Mutex
	hit := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		reply, ok := routes[key]
		if !ok {
			t.Errorf("unexpected request %s", key)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		mu.Lock()
		hit[key] = true
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(reply.status)
		_, _ = w.Write([]byte(reply.body))
	}))
	t.Cleanup(func() {
		server.Close()
		for key := range routes {
			if !hit[key] {
				t.Errorf("expected request %s was not made", key)
			}
		}
	})
	client, err := api.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

var (
	settingsNotFound      = settingsReadReply{http.StatusNotFound, `{"message":"not found"}`}
	settingsForbidden     = settingsReadReply{http.StatusForbidden, `{"message":"forbidden"}`}
	settingsActiveProject = settingsReadReply{http.StatusOK, fmt.Sprintf(`{"id":%q,"ref":%q,"status":"ACTIVE_HEALTHY"}`, testProjectRef, testProjectRef)}
	settingsActiveBranch  = settingsReadReply{http.StatusOK, fmt.Sprintf(`{"ref":%q,"status":"ACTIVE_HEALTHY"}`, testBranchRef)}
)

func TestSettingsResource_Read(t *testing.T) {
	t.Parallel()

	const database = `{"max_connections":100}`
	const apiSettings = `{"max_rows":1000}`

	testCases := map[string]struct {
		ref          string
		state        map[string]string
		routes       map[string]settingsReadReply
		wantRemoved  bool
		want         map[string]string
		wantWarnings []string
		wantError    string
	}{
		"healthy refresh makes no project lookup": {
			ref:   testProjectRef,
			state: map[string]string{"database": database},
			routes: map[string]settingsReadReply{
				"GET " + dbConfigApiPath: {http.StatusOK, `{"max_connections":200}`},
			},
			want: map[string]string{"database": `{"max_connections":200}`},
		},
		"healthy branch refresh makes no lookup": {
			ref:   testBranchRef,
			state: map[string]string{"database": database},
			routes: map[string]settingsReadReply{
				"GET " + branchProjectApiPath + "/config/database/postgres": {http.StatusOK, `{"max_connections":200}`},
			},
			want: map[string]string{"database": `{"max_connections":200}`},
		},
		"deleted project is removed from state": {
			ref:   testProjectRef,
			state: map[string]string{"database": database},
			routes: map[string]settingsReadReply{
				"GET " + dbConfigApiPath:             settingsNotFound,
				"GET " + projectApiPath:              settingsNotFound,
				"GET /v1/branches/" + testProjectRef: settingsNotFound,
			},
			wantRemoved: true,
		},
		"deleted project with no managed settings is removed from state": {
			ref: testProjectRef,
			routes: map[string]settingsReadReply{
				"GET " + projectApiPath:              settingsNotFound,
				"GET /v1/branches/" + testProjectRef: settingsNotFound,
			},
			wantRemoved: true,
		},
		"existing project with no managed settings is kept": {
			ref: testProjectRef,
			routes: map[string]settingsReadReply{
				"GET " + projectApiPath: settingsActiveProject,
			},
			want: map[string]string{"database": ""},
		},
		"endpoint 404 keeps the attribute and warns": {
			ref:   testProjectRef,
			state: map[string]string{"database": database},
			routes: map[string]settingsReadReply{
				"GET " + dbConfigApiPath: settingsNotFound,
				"GET " + projectApiPath:  settingsActiveProject,
			},
			want:         map[string]string{"database": database},
			wantWarnings: []string{"GET " + dbConfigApiPath + " returned status 404"},
		},
		"endpoint 406 keeps the attribute and warns": {
			ref:   testProjectRef,
			state: map[string]string{"database": database},
			routes: map[string]settingsReadReply{
				"GET " + dbConfigApiPath: {http.StatusNotAcceptable, `{"message":"not acceptable"}`},
				"GET " + projectApiPath:  settingsActiveProject,
			},
			want:         map[string]string{"database": database},
			wantWarnings: []string{"GET " + dbConfigApiPath + " returned status 406"},
		},
		"only the unavailable attribute warns": {
			ref:   testProjectRef,
			state: map[string]string{"database": database, "api": apiSettings},
			routes: map[string]settingsReadReply{
				"GET " + dbConfigApiPath:  {http.StatusOK, `{"max_connections":200}`},
				"GET " + postgrestApiPath: settingsNotFound,
				"GET " + projectApiPath:   settingsActiveProject,
			},
			want:         map[string]string{"database": `{"max_connections":200}`, "api": apiSettings},
			wantWarnings: []string{"GET " + postgrestApiPath + " returned status 404"},
		},
		"branch ref with an unavailable endpoint is kept and warns": {
			ref:   testBranchRef,
			state: map[string]string{"database": database},
			routes: map[string]settingsReadReply{
				"GET " + branchProjectApiPath + "/config/database/postgres": settingsNotFound,
				"GET " + branchProjectApiPath:                               settingsNotFound,
				"GET " + branchRefApiPath:                                   settingsActiveBranch,
			},
			want:         map[string]string{"database": database},
			wantWarnings: []string{"GET " + branchProjectApiPath + "/config/database/postgres returned status 404"},
		},
		"project lookup failure is an error": {
			ref:   testProjectRef,
			state: map[string]string{"database": database},
			routes: map[string]settingsReadReply{
				"GET " + dbConfigApiPath: settingsNotFound,
				// A 403 is not retried, which keeps the test fast.
				"GET " + projectApiPath: settingsForbidden,
			},
			wantError: "unable to read project, got status 403",
		},
		"branch lookup failure is an error about the project": {
			ref:   testProjectRef,
			state: map[string]string{"database": database},
			routes: map[string]settingsReadReply{
				"GET " + dbConfigApiPath:             settingsNotFound,
				"GET " + projectApiPath:              settingsNotFound,
				"GET /v1/branches/" + testProjectRef: settingsForbidden,
			},
			wantError: "unable to read project, got status 404 from the projects endpoint and status 403 from the branches endpoint",
		},
		"settings errors are reported without a lookup": {
			ref:   testProjectRef,
			state: map[string]string{"database": database},
			routes: map[string]settingsReadReply{
				"GET " + dbConfigApiPath: settingsForbidden,
			},
			wantError: "Unable to read database settings, got status 403",
		},
		"applied empty network restrictions stay empty array": {
			ref:   testProjectRef,
			state: map[string]string{"network": `{"restrictions":[]}`},
			routes: map[string]settingsReadReply{
				"GET " + networkRestrictionsApiPath: {http.StatusOK, `{"config":{"dbAllowedCidrs":[],"dbAllowedCidrsV6":[]},"status":"applied"}`},
			},
			want: map[string]string{"network": `{"restrictions":[]}`},
		},
		"never-applied network restrictions become null to surface drift": {
			ref:   testProjectRef,
			state: map[string]string{"network": `{"restrictions":[]}`},
			routes: map[string]settingsReadReply{
				"GET " + networkRestrictionsApiPath: {http.StatusOK, `{"config":{"dbAllowedCidrs":[],"dbAllowedCidrsV6":[]},"status":"stored"}`},
			},
			want: map[string]string{"network": ""},
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newTestSettingsResource(t, newSettingsReadClient(t, tc.routes))
			s := testResourceSchema(t, r)
			attrs := map[string]string{"id": tc.ref, "project_ref": tc.ref}
			maps.Copy(attrs, tc.state)
			prior := tfsdk.State{Schema: s, Raw: testObjectValue(t, s, attrs)}
			resp := &fwresource.ReadResponse{State: prior}
			r.Read(t.Context(), fwresource.ReadRequest{State: prior}, resp)

			if tc.wantError != "" {
				if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), tc.wantError) {
					t.Fatalf("diagnostics = %v, want an error containing %q", resp.Diagnostics, tc.wantError)
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatalf("unexpected error: %v", resp.Diagnostics)
			}
			if got := resp.State.Raw.IsNull(); got != tc.wantRemoved {
				t.Fatalf("state removed = %v, want %v", got, tc.wantRemoved)
			}
			warnings := resp.Diagnostics.Warnings()
			if len(warnings) != len(tc.wantWarnings) {
				t.Fatalf("warnings = %v, want %d", warnings, len(tc.wantWarnings))
			}
			for i, want := range tc.wantWarnings {
				if !strings.Contains(warnings[i].Detail(), want) {
					t.Errorf("warning %d = %q, want it to contain %q", i, warnings[i].Detail(), want)
				}
			}
			if tc.wantRemoved {
				return
			}
			var got SettingsResourceModel
			resp.Diagnostics.Append(resp.State.Get(t.Context(), &got)...)
			values := map[string]jsontypes.Normalized{"database": got.Database, "api": got.Api, "network": got.Network}
			for attr, want := range tc.want {
				if v := values[attr]; v.ValueString() != want {
					t.Errorf("%s = %q, want %q", attr, v.ValueString(), want)
				}
			}
		})
	}
}

func TestSettingsResource_ImportState(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		routes       map[string]settingsReadReply
		wantDatabase string
		wantNetwork  string
		wantStorage  bool
	}{
		// ImportState leaves the state with only an ID, so the Read that Terraform runs next removes it and
		// Terraform reports that the object does not exist.
		"deleted project reads no settings": {
			routes: map[string]settingsReadReply{
				"GET " + projectApiPath:              settingsNotFound,
				"GET /v1/branches/" + testProjectRef: settingsNotFound,
			},
		},
		"unavailable endpoint is left out without a warning": {
			routes: map[string]settingsReadReply{
				"GET " + projectApiPath:             settingsActiveProject,
				"GET " + dbConfigApiPath:            {http.StatusOK, `{"max_connections":100}`},
				"GET " + networkRestrictionsApiPath: {http.StatusOK, `{"config":{}}`},
				"GET " + postgrestApiPath:           {http.StatusOK, `{"db_schema":"public","max_rows":1000,"db_extra_search_path":"","db_pool":null}`},
				"GET " + authConfigApiPath:          {http.StatusOK, `{"site_url":"http://localhost:3000"}`},
				"GET " + storageConfigApiPath:       settingsNotFound,
				"GET " + sslEnforcementApiPath:      {http.StatusOK, `{"currentConfig":{"database":true},"appliedSuccessfully":true}`},
			},
			wantDatabase: `{"max_connections":100}`,
		},
		"imports never-applied network restrictions as null": {
			routes: map[string]settingsReadReply{
				"GET " + projectApiPath:             settingsActiveProject,
				"GET " + dbConfigApiPath:            {http.StatusOK, `{"max_connections":100}`},
				"GET " + networkRestrictionsApiPath: {http.StatusOK, `{"config":{"dbAllowedCidrs":[],"dbAllowedCidrsV6":[]},"status":"stored"}`},
				"GET " + postgrestApiPath:           {http.StatusOK, `{"db_schema":"public","max_rows":1000,"db_extra_search_path":"","db_pool":null}`},
				"GET " + authConfigApiPath:          {http.StatusOK, `{"site_url":"http://localhost:3000"}`},
				"GET " + storageConfigApiPath:       settingsNotFound,
				"GET " + sslEnforcementApiPath:      {http.StatusOK, `{"currentConfig":{"database":true},"appliedSuccessfully":true}`},
			},
			wantDatabase: `{"max_connections":100}`,
		},
		"imports applied empty network restrictions": {
			routes: map[string]settingsReadReply{
				"GET " + projectApiPath:             settingsActiveProject,
				"GET " + dbConfigApiPath:            {http.StatusOK, `{"max_connections":100}`},
				"GET " + networkRestrictionsApiPath: {http.StatusOK, `{"config":{"dbAllowedCidrs":[],"dbAllowedCidrsV6":[]},"status":"applied"}`},
				"GET " + postgrestApiPath:           {http.StatusOK, `{"db_schema":"public","max_rows":1000,"db_extra_search_path":"","db_pool":null}`},
				"GET " + authConfigApiPath:          {http.StatusOK, `{"site_url":"http://localhost:3000"}`},
				"GET " + storageConfigApiPath:       settingsNotFound,
				"GET " + sslEnforcementApiPath:      {http.StatusOK, `{"currentConfig":{"database":true},"appliedSuccessfully":true}`},
			},
			wantDatabase: `{"max_connections":100}`,
			wantNetwork:  `{"restrictions":[]}`,
		},
		"imports mixed IPv4 and IPv6 network restrictions": {
			routes: map[string]settingsReadReply{
				"GET " + projectApiPath:             settingsActiveProject,
				"GET " + dbConfigApiPath:            {http.StatusOK, `{"max_connections":100}`},
				"GET " + networkRestrictionsApiPath: {http.StatusOK, `{"config":{"dbAllowedCidrs":["203.0.113.1/32"],"dbAllowedCidrsV6":["2001:db8::/48"]},"status":"applied"}`},
				"GET " + postgrestApiPath:           {http.StatusOK, `{"db_schema":"public","max_rows":1000,"db_extra_search_path":"","db_pool":null}`},
				"GET " + authConfigApiPath:          {http.StatusOK, `{"site_url":"http://localhost:3000"}`},
				"GET " + storageConfigApiPath:       settingsNotFound,
				"GET " + sslEnforcementApiPath:      {http.StatusOK, `{"currentConfig":{"database":true},"appliedSuccessfully":true}`},
			},
			wantDatabase: `{"max_connections":100}`,
			wantNetwork:  `{"restrictions":["203.0.113.1/32","2001:db8::/48"]}`,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newTestSettingsResource(t, newSettingsReadClient(t, tc.routes))
			s := testResourceSchema(t, r)
			resp := &fwresource.ImportStateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(t.Context()), nil)}}
			r.ImportState(t.Context(), fwresource.ImportStateRequest{ID: testProjectRef}, resp)

			if len(resp.Diagnostics) != 0 {
				t.Fatalf("unexpected diagnostics: %v", resp.Diagnostics)
			}
			var got SettingsResourceModel
			resp.Diagnostics.Append(resp.State.Get(t.Context(), &got)...)
			if got.Id.ValueString() != testProjectRef {
				t.Errorf("id = %q, want %q", got.Id.ValueString(), testProjectRef)
			}
			if got.Database.ValueString() != tc.wantDatabase {
				t.Errorf("database = %q, want %q", got.Database.ValueString(), tc.wantDatabase)
			}
			if tc.wantNetwork != "" {
				if got.Network.ValueString() != tc.wantNetwork {
					t.Errorf("network = %q, want %q", got.Network.ValueString(), tc.wantNetwork)
				}
			} else if !got.Network.IsNull() {
				t.Errorf("network = %q, want null", got.Network.ValueString())
			}
			if !got.Storage.IsNull() {
				t.Errorf("storage = %q, want null", got.Storage.ValueString())
			}
		})
	}
}

func TestUpdateStorageConfigUnavailableReadBack(t *testing.T) {
	t.Parallel()

	const storage = `{"fileSizeLimit":52428800}`
	client := newSettingsReadClient(t, map[string]settingsReadReply{
		"PATCH " + storageConfigApiPath: {http.StatusOK, ``},
		"GET " + storageConfigApiPath:   settingsNotFound,
	})
	plan := SettingsResourceModel{
		ProjectRef: types.StringValue(testProjectRef),
		Storage:    jsontypes.NewNormalizedValue(storage),
	}

	if diags := updateStorageConfig(t.Context(), &plan, client); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if plan.Storage.ValueString() != storage {
		t.Errorf("storage = %q, want the planned %q", plan.Storage.ValueString(), storage)
	}
}

func TestParseNetworkConfig(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		field    string
		v4       []string
		v6       []string
		status   api.NetworkRestrictionsResponseStatus
		want     string
		wantNull bool
	}{
		"empty restrictions with nil API lists stays empty array when applied": {
			field:  `{"restrictions":[]}`,
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{"restrictions":[]}`,
		},
		"empty restrictions with empty API lists stays empty array when applied": {
			field:  `{"restrictions":[]}`,
			v4:     []string{},
			v6:     []string{},
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{"restrictions":[]}`,
		},
		"import with applied empty API response returns empty array": {
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{"restrictions":[]}`,
		},
		"import with never-applied API response returns null": {
			v4:       []string{},
			v6:       []string{},
			status:   api.NetworkRestrictionsResponseStatusStored,
			wantNull: true,
		},
		"refresh of empty restrictions with unapplied status returns null": {
			field:    `{"restrictions":[]}`,
			v4:       []string{},
			v6:       []string{},
			status:   api.NetworkRestrictionsResponseStatusStored,
			wantNull: true,
		},
		"import with mixed IPv4 and IPv6 returns API lists": {
			v4:     []string{"203.0.113.1/32"},
			v6:     []string{"2001:db8::/48"},
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{"restrictions":["203.0.113.1/32","2001:db8::/48"]}`,
		},
		"IPv6 before IPv4 preserves configured order": {
			field:  `{"restrictions":["2001:db8::/48","203.0.113.1/32"]}`,
			v4:     []string{"203.0.113.1/32"},
			v6:     []string{"2001:db8::/48"},
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{"restrictions":["2001:db8::/48","203.0.113.1/32"]}`,
		},
		"reordered same-family CIDRs keep configured order": {
			field:  `{"restrictions":["2001:db8:2::/48","203.0.113.2/32","2001:db8:1::/48","203.0.113.1/32"]}`,
			v4:     []string{"203.0.113.1/32", "203.0.113.2/32"},
			v6:     []string{"2001:db8:1::/48", "2001:db8:2::/48"},
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{"restrictions":["2001:db8:2::/48","203.0.113.2/32","2001:db8:1::/48","203.0.113.1/32"]}`,
		},
		"non-canonical IPv6 CIDR matches canonical API response": {
			field:  `{"restrictions":["2001:0db8::/48","203.0.113.1/32"]}`,
			v4:     []string{"203.0.113.1/32"},
			v6:     []string{"2001:db8::/48"},
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{"restrictions":["2001:0db8::/48","203.0.113.1/32"]}`,
		},
		"out-of-band CIDR change replaces prior list": {
			field:  `{"restrictions":["2001:db8::/48","203.0.113.1/32"]}`,
			v4:     []string{"203.0.113.1/32", "198.51.100.1/32"},
			v6:     []string{"2001:db8::/48"},
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{"restrictions":["203.0.113.1/32","198.51.100.1/32","2001:db8::/48"]}`,
		},
		"duplicate prior restrictions are refreshed from API": {
			field:  `{"restrictions":["203.0.113.1/32","203.0.113.1/32"]}`,
			v4:     []string{"203.0.113.1/32"},
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{"restrictions":["203.0.113.1/32"]}`,
		},
		"omitted restrictions key stays empty object": {
			field:  `{}`,
			status: api.NetworkRestrictionsResponseStatusApplied,
			want:   `{}`,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			field := jsontypes.NewNormalizedNull()
			if tc.field != "" {
				field = jsontypes.NewNormalizedValue(tc.field)
			}
			resp := &api.NetworkRestrictionsResponse{Status: tc.status}
			if tc.v4 != nil {
				resp.Config.DbAllowedCidrs = &tc.v4
			}
			if tc.v6 != nil {
				resp.Config.DbAllowedCidrsV6 = &tc.v6
			}
			got, err := parseNetworkConfig(field, resp)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantNull {
				if !got.IsNull() {
					t.Errorf("got %s, want null", got.ValueString())
				}
				return
			}
			if got.ValueString() != tc.want {
				t.Errorf("got %s, want %s", got.ValueString(), tc.want)
			}
		})
	}
}

func TestSettingsResource_ValidateConfig(t *testing.T) {
	t.Parallel()

	r := newTestSettingsResource(t, nil)
	s := testResourceSchema(t, r)

	testCases := map[string]struct {
		network     string
		nullNetwork bool
		unknown     bool
		wantErrors  []string
	}{
		"null network": {
			nullNetwork: true,
		},
		"unknown network": {
			unknown: true,
		},
		"empty restrictions": {
			network: `{"restrictions":[]}`,
		},
		"valid restrictions": {
			network: `{"restrictions":["2001:db8::/48","203.0.113.1/32"]}`,
		},
		"missing restrictions": {
			network:    `{}`,
			wantErrors: []string{"network.restrictions must be set to a list of CIDRs"},
		},
		"null restrictions": {
			network:    `{"restrictions":null}`,
			wantErrors: []string{"network.restrictions must be set to a list of CIDRs"},
		},
		"misspelled key": {
			network:    `{"restriction":["203.0.113.1/32"]}`,
			wantErrors: []string{"network.restrictions must be set to a list of CIDRs"},
		},
		"null network document": {
			network:    `null`,
			wantErrors: []string{"network.restrictions must be set to a list of CIDRs"},
		},
		"non-list restrictions": {
			network:    `{"restrictions":"203.0.113.1/32"}`,
			wantErrors: []string{"network must be a JSON object with a restrictions list"},
		},
		"duplicate IPv4 CIDR": {
			network:    `{"restrictions":["203.0.113.1/32","203.0.113.1/32"]}`,
			wantErrors: []string{`entries "203.0.113.1/32" and "203.0.113.1/32" are the same network`},
		},
		"duplicate non-canonical IPv6 CIDR": {
			network:    `{"restrictions":["2001:db8::/48","2001:0db8::/48"]}`,
			wantErrors: []string{`entries "2001:db8::/48" and "2001:0db8::/48" are the same network`},
		},
		"multiple duplicate pairs": {
			network: `{"restrictions":["2001:db8::/48","2001:0db8::/48","203.0.113.1/32","203.0.113.1/32"]}`,
			wantErrors: []string{
				`entries "2001:db8::/48" and "2001:0db8::/48" are the same network`,
				`entries "203.0.113.1/32" and "203.0.113.1/32" are the same network`,
			},
		},
		"invalid CIDR": {
			network:    `{"restrictions":["not-a-cidr"]}`,
			wantErrors: []string{`entry "not-a-cidr" is not a valid CIDR`},
		},
		"address without prefix length": {
			network:    `{"restrictions":["203.0.113.1"]}`,
			wantErrors: []string{`entry "203.0.113.1" is not a valid CIDR`},
		},
		"non-public and wide networks": {
			network: `{"restrictions":["10.0.0.0/8","fd00::/8","127.0.0.1/32","fe80::/64","224.0.0.0/24","0.0.0.0/0","::/0"]}`,
		},
		"IPv4-mapped IPv6 network": {
			network:    `{"restrictions":["::ffff:203.0.113.0/120"]}`,
			wantErrors: []string{`"::ffff:203.0.113.0/120" is an IPv4-mapped IPv6 network; use 203.0.113.0/24`},
		},
		"IPv6 with an IPv4 part": {
			network:    `{"restrictions":["64:ff9b::192.0.2.0/120"]}`,
			wantErrors: []string{`"64:ff9b::192.0.2.0/120" writes an IPv6 address with an IPv4 part; use 64:ff9b::c000:200/120`},
		},
		"IPv4-mapped IPv6 network with host bits set": {
			network:    `{"restrictions":["::ffff:203.0.113.1/120"]}`,
			wantErrors: []string{`"::ffff:203.0.113.1/120" is an IPv4-mapped IPv6 network; use 203.0.113.0/24`},
		},
		"whole IPv4-mapped IPv6 range": {
			network:    `{"restrictions":["::ffff:0:0/96"]}`,
			wantErrors: []string{`"::ffff:0:0/96" is an IPv4-mapped IPv6 network; use 0.0.0.0/0`},
		},
		"prefix shorter than the IPv4-mapped range": {
			network:    `{"restrictions":["::ffff:0:0/95"]}`,
			wantErrors: []string{`"::ffff:0:0/95" has host bits set; use ::fffe:0:0/95`},
		},
		"IPv4-compatible IPv6 network": {
			network:    `{"restrictions":["::203.0.113.0/120"]}`,
			wantErrors: []string{`"::203.0.113.0/120" writes an IPv6 address with an IPv4 part; use ::cb00:7100/120`},
		},
		"IPv6 zone": {
			network:    `{"restrictions":["fe80::%eth0/64"]}`,
			wantErrors: []string{`entry "fe80::%eth0/64" is not a valid CIDR`},
		},
		"empty entry": {
			network:    `{"restrictions":["203.0.113.0/24",""]}`,
			wantErrors: []string{`entry "" is not a valid CIDR`},
		},
		"entry with surrounding spaces": {
			network:    `{"restrictions":[" 203.0.113.0/24"]}`,
			wantErrors: []string{`entry " 203.0.113.0/24" is not a valid CIDR`},
		},
		"IPv4 octet with leading zeros": {
			network:    `{"restrictions":["203.0.113.010/32"]}`,
			wantErrors: []string{`entry "203.0.113.010/32" is not a valid CIDR (ParseAddr("203.0.113.010"): IPv4 field has octet with leading zero)`},
		},
		"prefix length with leading zeros": {
			network:    `{"restrictions":["2001:db8::/048"]}`,
			wantErrors: []string{`entry "2001:db8::/048" is not a valid CIDR (bad bits after slash: "048")`},
		},
		"IPv4 host bits set": {
			network:    `{"restrictions":["203.0.113.1/24"]}`,
			wantErrors: []string{`"203.0.113.1/24" has host bits set; use 203.0.113.0/24`},
		},
		"IPv6 host bits set": {
			network:    `{"restrictions":["2001:db8::1/48"]}`,
			wantErrors: []string{`"2001:db8::1/48" has host bits set; use 2001:db8::/48`},
		},
		"every bad entry reported": {
			network: `{"restrictions":["not-a-cidr","::ffff:203.0.113.0/120","203.0.113.0/24","203.0.113.1/24","198.51.100.0/24","198.51.100.0/24"]}`,
			wantErrors: []string{
				`entry "not-a-cidr" is not a valid CIDR`,
				"is an IPv4-mapped IPv6 network",
				`"203.0.113.1/24" has host bits set`,
				`entries "198.51.100.0/24" and "198.51.100.0/24" are the same network`,
			},
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			attrs := map[string]string{"project_ref": testProjectRef}
			if !tc.nullNetwork && !tc.unknown {
				attrs["network"] = tc.network
			}
			raw := testObjectValue(t, s, attrs)
			if tc.unknown {
				vals := map[string]tftypes.Value{}
				if err := raw.As(&vals); err != nil {
					t.Fatal(err)
				}
				vals["network"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
				raw = tftypes.NewValue(raw.Type(), vals)
			}

			req := fwresource.ValidateConfigRequest{
				Config: tfsdk.Config{Schema: s, Raw: raw},
			}
			resp := &fwresource.ValidateConfigResponse{}
			r.ValidateConfig(t.Context(), req, resp)

			errs := resp.Diagnostics.Errors()
			if len(errs) != len(tc.wantErrors) {
				t.Fatalf("got %d errors (%v), want %d (%v)", len(errs), errs, len(tc.wantErrors), tc.wantErrors)
			}
			for i, want := range tc.wantErrors {
				if errs[i].Summary() != "Invalid Network Restrictions" {
					t.Errorf("error[%d] summary = %q, want %q", i, errs[i].Summary(), "Invalid Network Restrictions")
				}
				if !strings.Contains(errs[i].Detail(), want) {
					t.Errorf("error[%d] detail = %q, want it to contain %q", i, errs[i].Detail(), want)
				}
				withPath, ok := errs[i].(diag.DiagnosticWithPath)
				if !ok || !withPath.Path().Equal(path.Root("network")) {
					t.Errorf("error[%d] path = %v, want network", i, withPath)
				}
			}
		})
	}
}

func TestSettingsResource_ValidateConfigStorage(t *testing.T) {
	t.Parallel()

	r := newTestSettingsResource(t, nil)
	s := testResourceSchema(t, r)

	const (
		iceberg = "storage.features.icebergCatalog must also set "
		vector  = "storage.features.vectorBuckets must also set "
	)
	testCases := map[string]struct {
		storage    any
		network    string
		wantErrors []string
	}{
		"not set":         {storage: nil},
		"unknown":         {storage: tftypes.UnknownValue},
		"JSON null":       {storage: `null`, wantErrors: []string{"storage must be a JSON object, got null"}},
		"no features":     {storage: `{"fileSizeLimit":52428800}`},
		"null features":   {storage: `{"features":{"icebergCatalog":null,"vectorBuckets":null}}`},
		"other features":  {storage: `{"features":{"imageTransformation":{"enabled":true}}}`},
		"all fields set":  {storage: `{"features":{"icebergCatalog":{"enabled":true,"maxCatalogs":2,"maxNamespaces":5,"maxTables":10},"vectorBuckets":{"enabled":true,"maxBuckets":5,"maxIndexes":10}}}`},
		"explicit 0":      {storage: `{"features":{"icebergCatalog":{"enabled":false,"maxCatalogs":0,"maxNamespaces":0,"maxTables":0},"vectorBuckets":{"enabled":false,"maxBuckets":0,"maxIndexes":0}}}`},
		"null limit":      {storage: `{"features":{"vectorBuckets":{"enabled":true,"maxBuckets":5,"maxIndexes":null}}}`, wantErrors: []string{vector + "maxIndexes."}},
		"iceberg enabled": {storage: `{"features":{"icebergCatalog":{"maxCatalogs":2,"maxNamespaces":5,"maxTables":10}}}`, wantErrors: []string{iceberg + "enabled."}},
		"maxCatalogs":     {storage: `{"features":{"icebergCatalog":{"enabled":true,"maxNamespaces":5,"maxTables":10}}}`, wantErrors: []string{iceberg + "maxCatalogs."}},
		"maxNamespaces":   {storage: `{"features":{"icebergCatalog":{"enabled":true,"maxCatalogs":2,"maxTables":10}}}`, wantErrors: []string{iceberg + "maxNamespaces."}},
		"maxTables":       {storage: `{"features":{"icebergCatalog":{"enabled":true,"maxCatalogs":2,"maxNamespaces":5}}}`, wantErrors: []string{iceberg + "maxTables."}},
		"vector enabled":  {storage: `{"features":{"vectorBuckets":{"maxBuckets":5,"maxIndexes":10}}}`, wantErrors: []string{vector + "enabled."}},
		"maxBuckets":      {storage: `{"features":{"vectorBuckets":{"enabled":true,"maxIndexes":10}}}`, wantErrors: []string{vector + "maxBuckets."}},
		"maxIndexes":      {storage: `{"features":{"vectorBuckets":{"enabled":true,"maxBuckets":5}}}`, wantErrors: []string{vector + "maxIndexes."}},
		"both incomplete": {
			storage: `{"features":{"icebergCatalog":{"enabled":true},"vectorBuckets":{}}}`,
			wantErrors: []string{
				iceberg + "maxCatalogs, maxNamespaces, maxTables.",
				vector + "enabled, maxBuckets, maxIndexes.",
			},
		},
		"with a valid network": {
			network:    `{"restrictions":[]}`,
			storage:    `null`,
			wantErrors: []string{"storage must be a JSON object, got null"},
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			attrs := map[string]string{"project_ref": testProjectRef}
			if tc.network != "" {
				attrs["network"] = tc.network
			}
			raw := testObjectValue(t, s, attrs)
			vals := map[string]tftypes.Value{}
			if err := raw.As(&vals); err != nil {
				t.Fatal(err)
			}
			vals["storage"] = tftypes.NewValue(tftypes.String, tc.storage)

			req := fwresource.ValidateConfigRequest{
				Config: tfsdk.Config{Schema: s, Raw: tftypes.NewValue(raw.Type(), vals)},
			}
			resp := &fwresource.ValidateConfigResponse{}
			r.ValidateConfig(t.Context(), req, resp)

			errs := resp.Diagnostics.Errors()
			if len(errs) != len(tc.wantErrors) {
				t.Fatalf("got %d errors (%v), want %d (%v)", len(errs), errs, len(tc.wantErrors), tc.wantErrors)
			}
			for i, want := range tc.wantErrors {
				if !strings.Contains(errs[i].Detail(), want) {
					t.Errorf("error[%d] detail = %q, want it to contain %q", i, errs[i].Detail(), want)
				}
				withPath, ok := errs[i].(diag.DiagnosticWithPath)
				if !ok || !withPath.Path().Equal(path.Root("storage")) {
					t.Errorf("error[%d] path = %v, want storage", i, withPath)
				}
			}
		})
	}
}

func TestUpdateStorageConfigReadBack(t *testing.T) {
	t.Parallel()

	const storage = `{"fileSizeLimit":1048577,"features":{"purgeCache":{"enabled":true},"icebergCatalog":{"enabled":true,"maxCatalogs":2,"maxNamespaces":5,"maxTables":10}}}`
	patches := 0
	client := testhttp.NewClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != storageConfigApiPath {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		switch r.Method {
		case http.MethodPatch:
			patches++
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
			}
			if same, err := jsonvalue.Equal(string(body), storage); err != nil || !same {
				t.Errorf("PATCH body = %s, want %s (error: %v)", body, storage, err)
			}
			w.WriteHeader(http.StatusOK)
			return
		case http.MethodGet:
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
		// fileSizeLimit differs from the plan, to tell the read-back value from the planned one.
		testhttp.Reply{Status: http.StatusOK, Body: `{
			"fileSizeLimit": 1048576,
			"features": {
				"purgeCache": {"enabled": true},
				"icebergCatalog": {"enabled": true, "maxCatalogs": 2, "maxNamespaces": 5, "maxTables": 10}
			},
			"migrationVersion": "x"
		}`}.Write(w)
	})
	plan := SettingsResourceModel{
		ProjectRef: types.StringValue(testProjectRef),
		Storage:    jsontypes.NewNormalizedValue(storage),
	}

	if diags := updateStorageConfig(t.Context(), &plan, client); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if patches != 1 {
		t.Errorf("got %d PATCH requests, want 1", patches)
	}
	want := `{"fileSizeLimit":1048576,"features":{"purgeCache":{"enabled":true},"icebergCatalog":{"enabled":true,"maxCatalogs":2,"maxNamespaces":5,"maxTables":10}}}`
	if same, err := jsonvalue.Equal(plan.Storage.ValueString(), want); err != nil || !same {
		t.Errorf("storage = %s, want %s (error: %v)", plan.Storage.ValueString(), want, err)
	}
}

func TestUpdateNetworkConfigInvalidEntry(t *testing.T) {
	t.Parallel()

	plan := SettingsResourceModel{
		ProjectRef: types.StringValue(testProjectRef),
		Network:    jsontypes.NewNormalizedValue(`{"restrictions":["not-a-cidr"]}`),
	}
	// An empty route map fails the test if any HTTP request is sent.
	client := newSettingsReadClient(t, nil)
	diags := updateNetworkConfig(t.Context(), &plan, client)
	if len(diags.Errors()) != 1 {
		t.Fatalf("got %d errors (%v), want 1", len(diags.Errors()), diags.Errors())
	}
	err := diags.Errors()[0]
	if err.Summary() != "Invalid Network Restrictions" {
		t.Errorf("summary = %q, want %q", err.Summary(), "Invalid Network Restrictions")
	}
	// The message matches the one ValidateConfig reports for the same entry.
	want := `network.restrictions entry "not-a-cidr" is not a valid CIDR (no '/'). Use a network in CIDR notation, such as 203.0.113.0/24.`
	if err.Detail() != want {
		t.Errorf("detail = %q, want %q", err.Detail(), want)
	}
	withPath, ok := err.(diag.DiagnosticWithPath)
	if !ok || !withPath.Path().Equal(path.Root("network")) {
		t.Errorf("path = %v, want network", withPath)
	}
}

func TestNetworkConfigRoundTrip(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		network string
		wantV4  []string
		wantV6  []string
		replyV4 []string
		replyV6 []string
	}{
		"empty restrictions remain empty array": {
			network: `{"restrictions":[]}`,
			wantV4:  []string{},
			wantV6:  []string{},
		},
		"IPv6 before IPv4 round trips without drift": {
			network: `{"restrictions":["2001:db8::/48","203.0.113.1/32"]}`,
			wantV4:  []string{"203.0.113.1/32"},
			wantV6:  []string{"2001:db8::/48"},
			replyV4: []string{"203.0.113.1/32"},
			replyV6: []string{"2001:db8::/48"},
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				resp := api.NetworkRestrictionsResponse{Status: api.NetworkRestrictionsResponseStatusApplied}
				if tc.replyV4 != nil {
					resp.Config.DbAllowedCidrs = &tc.replyV4
				}
				if tc.replyV6 != nil {
					resp.Config.DbAllowedCidrsV6 = &tc.replyV6
				}
				switch {
				case r.Method == http.MethodPost && r.URL.Path == networkRestrictionsApiPath+"/apply":
					var req api.NetworkRestrictionsRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Errorf("decode POST body: %v", err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if req.DbAllowedCidrs == nil || !reflect.DeepEqual(*req.DbAllowedCidrs, tc.wantV4) {
						t.Errorf("POST dbAllowedCidrs = %v, want %v", req.DbAllowedCidrs, tc.wantV4)
					}
					if req.DbAllowedCidrsV6 == nil || !reflect.DeepEqual(*req.DbAllowedCidrsV6, tc.wantV6) {
						t.Errorf("POST dbAllowedCidrsV6 = %v, want %v", req.DbAllowedCidrsV6, tc.wantV6)
					}
					w.WriteHeader(http.StatusCreated)
					_ = json.NewEncoder(w).Encode(resp)
				case r.Method == http.MethodGet && r.URL.Path == networkRestrictionsApiPath:
					w.WriteHeader(http.StatusOK)
					_ = json.NewEncoder(w).Encode(resp)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			client, err := api.NewClientWithResponses(server.URL)
			if err != nil {
				t.Fatal(err)
			}

			model := SettingsResourceModel{
				Id:         types.StringValue(testProjectRef),
				ProjectRef: types.StringValue(testProjectRef),
				Network:    jsontypes.NewNormalizedValue(tc.network),
			}
			if diags := updateNetworkConfig(t.Context(), &model, client); diags.HasError() {
				t.Fatalf("updateNetworkConfig diagnostics: %v", diags)
			}
			if model.Network.ValueString() != tc.network {
				t.Fatalf("after update: network = %s, want %s", model.Network.ValueString(), tc.network)
			}
			if diags := readNetworkConfig(t.Context(), &model, client); diags.HasError() {
				t.Fatalf("readNetworkConfig diagnostics: %v", diags)
			}
			if model.Network.ValueString() != tc.network {
				t.Fatalf("after read: network = %s, want %s", model.Network.ValueString(), tc.network)
			}
		})
	}
}

// newTestSettingsResource builds the resource through its constructor, which sets the default timeouts, and points it
// at client.
func newTestSettingsResource(t *testing.T, client *api.ClientWithResponses) *settingsResource {
	t.Helper()
	r, ok := NewSettingsResource().(*settingsResource)
	if !ok {
		t.Fatalf("NewSettingsResource returned %T, want *settingsResource", NewSettingsResource())
	}
	r.SetClient(client)
	return r
}

func TestSettingsResource_RewrittenAuthValues(t *testing.T) {
	t.Parallel()

	type values = map[string]any
	type testCase struct {
		configured values
		returned   values
		// want is nil when state must keep the configured values.
		want values
	}
	testCases := map[string]testCase{
		"uri_allow_list whitespace": {
			configured: values{"uri_allow_list": "https://a.example.com,\n https://b.example.com"},
			returned:   values{"uri_allow_list": "https://a.example.com,https://b.example.com"},
		},
		"byte order mark": {
			configured: values{"site_url": "\ufeffhttps://example.com", "uri_allow_list": "\ufeffhttps://a.example.com"},
			returned:   values{"site_url": "https://example.com", "uri_allow_list": "https://a.example.com"},
		},
		"sessions_tags": {
			configured: values{"sessions_tags": "a,b,"},
			returned:   values{"sessions_tags": "a, b"},
		},
		"webauthn names": {
			configured: values{"webauthn_rp_display_name": " Example ", "webauthn_rp_id": " Example.com "},
			returned:   values{"webauthn_rp_display_name": "Example", "webauthn_rp_id": "example.com"},
		},
		"webauthn web origins": {
			configured: values{"webauthn_rp_origins": "https://Example.com:443/, http://LocalHost:80, https://b.example.com:8443,"},
			returned:   values{"webauthn_rp_origins": "https://example.com,http://localhost,https://b.example.com:8443"},
		},
		"webauthn app origin": {
			configured: values{"webauthn_rp_origins": " android:apk-key-hash:AbC "},
			returned:   values{"webauthn_rp_origins": "android:apk-key-hash:AbC"},
		},
		"field the API does not trim": {
			configured: values{"nimbus_oauth_client_id": "nimbus "},
			returned:   values{"nimbus_oauth_client_id": "nimbus"},
			want:       values{"nimbus_oauth_client_id": "nimbus"},
		},
		"changed outside Terraform": {
			configured: values{"site_url": "https://example.com\n", "sessions_tags": "a,b", "webauthn_rp_origins": "https://a.example.com/"},
			returned:   values{"site_url": "https://other.example.com", "sessions_tags": "a", "webauthn_rp_origins": "https://b.example.com"},
			want:       values{"site_url": "https://other.example.com", "sessions_tags": "a", "webauthn_rp_origins": "https://b.example.com"},
		},
	}
	for _, key := range []string{
		"site_url", "saml_external_url",
		"external_azure_url", "external_gitlab_url", "external_keycloak_url", "external_workos_url",
		"external_github_client_id", "external_linkedin_oidc_client_id", "external_slack_oidc_client_id",
		"hook_after_user_created_uri", "hook_before_user_created_uri", "hook_custom_access_token_uri",
		"hook_mfa_verification_attempt_uri", "hook_password_verification_attempt_uri", "hook_send_email_uri", "hook_send_sms_uri",
	} {
		testCases["trimmed "+key] = testCase{
			configured: values{key: " https://example.com/x\n"},
			returned:   values{key: "https://example.com/x"},
		}
	}
	for _, provider := range []string{"apple", "google"} {
		id, additional := "external_"+provider+"_client_id", "external_"+provider+"_additional_client_ids"
		testCases[provider+" additional IDs joined"] = testCase{
			configured: values{id: " one", additional: "two, three"},
			returned:   values{id: "one,two,three", additional: nil},
		}
		testCases[provider+" additional IDs joined after an empty value was saved"] = testCase{
			configured: values{id: "one", additional: "two"},
			returned:   values{id: "one,two", additional: ""},
		}
		testCases[provider+" additional IDs joined with an older value still saved"] = testCase{
			configured: values{id: "one", additional: "two"},
			returned:   values{id: "one,two", additional: "old"},
		}
		testCases[provider+" additional IDs with only separators"] = testCase{
			configured: values{id: "one", additional: ","},
			returned:   values{id: "one", additional: ""},
		}
		testCases[provider+" blank additional IDs with a null client ID"] = testCase{
			configured: values{id: nil, additional: " "},
			returned:   values{id: "", additional: nil},
		}
		testCases[provider+" additional IDs with a null client ID"] = testCase{
			configured: values{id: nil, additional: "two"},
			returned:   values{id: "two", additional: nil},
		}
		testCases[provider+" additional IDs only"] = testCase{
			configured: values{additional: "two"},
			returned:   values{id: "two", additional: nil},
		}
		testCases[provider+" additional ID removed outside Terraform"] = testCase{
			configured: values{id: "one", additional: "two,three"},
			returned:   values{id: "one,two", additional: nil},
			want:       values{id: "one,two", additional: ""},
		}
		testCases[provider+" all additional IDs removed outside Terraform"] = testCase{
			configured: values{id: "one", additional: "two"},
			returned:   values{id: "one", additional: nil},
			want:       values{id: "one", additional: ""},
		}
	}

	operations := map[string]struct {
		method string
		run    func(context.Context, *SettingsResourceModel, *api.ClientWithResponses) diag.Diagnostics
	}{
		"read":   {http.MethodGet, readAuthConfig},
		"update": {http.MethodPatch, updateAuthConfig},
	}

	for name, tc := range testCases {
		for operation, op := range operations {
			t.Run(name+" on "+operation, func(t *testing.T) {
				t.Parallel()
				// The response needs smtp_admin_email: without it the conversion fails and yields an empty body.
				response := values{"smtp_admin_email": nil}
				maps.Copy(response, tc.returned)
				body, err := json.Marshal(response)
				if err != nil {
					t.Fatal(err)
				}
				configured, err := json.Marshal(tc.configured)
				if err != nil {
					t.Fatal(err)
				}
				var requests atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					if r.Method != op.method || r.URL.Path != authConfigApiPath {
						t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					}
					// Update must send the values as configured: the rewrites are the API's to make.
					if r.Method == http.MethodPatch {
						var sent values
						if err := json.NewDecoder(r.Body).Decode(&sent); err != nil || !maps.Equal(sent, tc.configured) {
							t.Errorf("request body = %v (error %v), want %v", sent, err, tc.configured)
						}
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write(body)
				}))
				t.Cleanup(server.Close)
				client, err := api.NewClientWithResponses(server.URL)
				if err != nil {
					t.Fatal(err)
				}
				model := SettingsResourceModel{
					Id:         types.StringValue(testProjectRef),
					ProjectRef: types.StringValue(testProjectRef),
					Auth:       jsontypes.NewNormalizedValue(string(configured)),
				}
				if diags := op.run(t.Context(), &model, client); diags.HasError() {
					t.Fatalf("unexpected error: %v", diags)
				}

				if n := requests.Load(); n != 1 {
					t.Fatalf("requests = %d, want 1", n)
				}

				var got values
				if err := json.Unmarshal([]byte(model.Auth.ValueString()), &got); err != nil {
					t.Fatal(err)
				}
				want := tc.want
				if want == nil {
					want = tc.configured
				}
				if !maps.Equal(got, want) {
					t.Errorf("auth = %v, want %v", got, want)
				}
			})
		}
	}
}
