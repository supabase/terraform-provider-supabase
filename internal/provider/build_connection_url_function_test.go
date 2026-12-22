package provider

import (
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/supabase/terraform-provider-supabase/examples"
)

// Plans the embedded documentation example. The branch is created in the same configuration, so its connection details
// are unknown at plan time and planning makes no API calls.
func TestAccBuildConnectionURLFunction_example(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_10_0),
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config:             offlineProviderConfig + examples.BuildConnectionURLFunctionConfig,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// Applies the query parameters example and checks the URL endings that its comments promise. It needs no API.
func TestAccBuildConnectionURLFunction_queryParametersExample(t *testing.T) {
	const outputs = `
output "app" {
  value = nonsensitive(local.app_database_url)
}

output "worker" {
  value = nonsensitive(local.worker_database_url)
}
`
	resource.ParallelTest(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config:          examples.BuildConnectionURLFunctionQueryParametersConfig + outputs,
				ConfigVariables: config.Variables{"database_password": config.StringVariable("secret")},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownOutputValue("app",
						knownvalue.StringRegexp(regexp.MustCompile(`/postgres\?application_name=my-app&connect_timeout=10&sslmode=require$`))),
					statecheck.ExpectKnownOutputValue("worker",
						knownvalue.StringRegexp(regexp.MustCompile(`/postgres\?sslmode=require$`))),
				},
			},
		},
	})
}

// Calls the function through Terraform with known values. It needs no API.
func TestAccBuildConnectionURLFunction_basic(t *testing.T) {
	resource.ParallelTest(t, resource.TestCase{
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_8_0),
		},
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
		Steps: []resource.TestStep{
			{
				Config: `
output "url" {
  value = provider::supabase::build_connection_url("postgres", "p@ss word", "db.example.com", 5432, "postgres")
}
`,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownOutputValue("url",
						knownvalue.StringExact("postgresql://postgres:p%40ss%20word@db.example.com:5432/postgres")),
				},
			},
			{
				Config: `
output "url" {
  value = provider::supabase::build_connection_url("postgres", "secret", "db.example.com", 5432, "postgres", {
    sslmode         = "require"
    connect_timeout = 10
  })
}
`,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownOutputValue("url",
						knownvalue.StringRegexp(regexp.MustCompile(`@db\.example\.com:5432/postgres\?connect_timeout=10&sslmode=require$`))),
				},
			},
			{
				Config: `
output "url" {
  value = provider::supabase::build_connection_url("postgres", "secret", "db.example.com", 5432, "postgres", {}, {})
}
`,
				ExpectError: regexp.MustCompile(`pass\s+at\s+most\s+one\s+map`),
			},
			{
				Config: `
output "url" {
  value = provider::supabase::build_connection_url("postgres", "secret", "db.example.com", 70000, "postgres")
}
`,
				ExpectError: regexp.MustCompile(`must\s+be\s+between\s+1\s+and\s+65535`),
			},
			{
				Config: `
output "url" {
  value = provider::supabase::build_connection_url("postgres", "secret", "db.example.com:6543", 5432, "postgres")
}
`,
				ExpectError: regexp.MustCompile(`pass\s+the\s+port\s+as\s+its\s+own\s+argument`),
			},
			{
				Config: `
output "url" {
  value = provider::supabase::build_connection_url("postgres", null, "db.example.com", 5432, "postgres")
}
`,
				ExpectError: regexp.MustCompile(`argument\s+must\s+not\s+be\s+null`),
			},
		},
	})
}

// Terraform rejects a sensitive or ephemeral value in a plain output, so these errors show that the URL keeps the
// protection of the password it contains.
func TestAccBuildConnectionURLFunction_protectsPassword(t *testing.T) {
	for name, tc := range map[string]struct {
		argument string
		want     string
	}{
		"sensitive": {argument: "sensitive", want: "Output refers to sensitive values"},
		"ephemeral": {argument: "ephemeral", want: "Ephemeral value not allowed"},
	} {
		t.Run(name, func(t *testing.T) {
			resource.ParallelTest(t, resource.TestCase{
				TerraformVersionChecks: []tfversion.TerraformVersionCheck{
					tfversion.SkipBelow(tfversion.Version1_10_0),
				},
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactoriesActual,
				Steps: []resource.TestStep{
					{
						Config: `
variable "password" {
  type    = string
  default = "secret"
  ` + tc.argument + ` = true
}

output "url" {
  value = provider::supabase::build_connection_url("postgres", var.password, "db.example.com", 5432, "postgres")
}
`,
						ExpectError: regexp.MustCompile(tc.want),
					},
				},
			})
		})
	}
}

func TestBuildConnectionURLFunction_Definition(t *testing.T) {
	t.Parallel()

	f := NewBuildConnectionURLFunction()
	var metadata function.MetadataResponse
	f.Metadata(t.Context(), function.MetadataRequest{}, &metadata)
	if metadata.Name != "build_connection_url" {
		t.Errorf("Name = %q, want build_connection_url", metadata.Name)
	}

	var definition function.DefinitionResponse
	f.Definition(t.Context(), function.DefinitionRequest{}, &definition)
	var validation function.DefinitionValidateResponse
	definition.Definition.ValidateImplementation(t.Context(), function.DefinitionValidateRequest{FuncName: metadata.Name}, &validation)
	if validation.Diagnostics.HasError() {
		t.Errorf("invalid definition: %v", validation.Diagnostics)
	}
}

func TestBuildConnectionURLFunction_Run(t *testing.T) {
	t.Parallel()

	reserved := "a:b@c/d?e#f[g]h%i+j k&l=m$n,o;p\"q\\r"
	for name, tc := range map[string]struct {
		user, password, host string
		port                 int64
		database             string
		// want is the expected URL without its scheme, which the linter would report as a hardcoded credential.
		want string
	}{
		"plain": {
			user: "postgres", password: "secret", host: "db.example.com", port: 5432, database: "postgres",
			want: "postgres:secret@db.example.com:5432/postgres",
		},
		"pooler user": {
			user: "postgres.ref", password: "secret", host: "pooler.example.com", port: 6543, database: "postgres",
			want: "postgres.ref:secret@pooler.example.com:6543/postgres",
		},
		"space is percent-encoded and plus is escaped": {
			user: "a b", password: "c d+e", host: "db.example.com", port: 5432, database: "postgres",
			want: "a%20b:c%20d%2Be@db.example.com:5432/postgres",
		},
		"reserved and non-ASCII characters": {
			user: reserved, password: reserved + "é", host: "db.example.com", port: 5432, database: "postgres",
		},
		"other database": {
			user: "postgres", password: "secret", host: "db.example.com", port: 5432, database: "my app/db?x",
			want: "postgres:secret@db.example.com:5432/my%20app%2Fdb%3Fx",
		},
		"IPv6 host with a zone": {
			user: "postgres", password: "secret", host: "fe80::1%eth0", port: 5432, database: "postgres",
			want: "postgres:secret@[fe80::1%25eth0]:5432/postgres",
		},
		"IPv6 host": {
			user: "postgres", password: "secret", host: "2001:db8::1", port: 5432, database: "postgres",
			want: "postgres:secret@[2001:db8::1]:5432/postgres",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			req := function.RunRequest{Arguments: function.NewArgumentsData([]attr.Value{
				types.StringValue(tc.user), types.StringValue(tc.password), types.StringValue(tc.host), types.Int64Value(tc.port),
				types.StringValue(tc.database),
				testQueryParameters(),
			})}
			resp := function.RunResponse{Result: function.NewResultData(types.StringUnknown())}
			NewBuildConnectionURLFunction().Run(t.Context(), req, &resp)
			if resp.Error != nil {
				t.Fatalf("unexpected error: %v", resp.Error)
			}
			result, ok := resp.Result.Value().(types.String)
			if !ok {
				t.Fatalf("result is a %T, want types.String", resp.Result.Value())
			}
			got := result.ValueString()
			if want := "postgresql://" + tc.want; tc.want != "" && got != want {
				t.Errorf("got %q, want %q", got, want)
			}

			// Whatever the input, a URL parser gets the original values back.
			parsed, err := url.Parse(got)
			if err != nil {
				t.Fatalf("result doesn't parse: %v", err)
			}
			password, _ := parsed.User.Password()
			if got := strings.TrimPrefix(parsed.Path, "/"); got != tc.database {
				t.Errorf("parsed database %q, want %q", got, tc.database)
			}
			if parsed.User.Username() != tc.user || password != tc.password || parsed.Hostname() != tc.host {
				t.Errorf("parsed user %q, password %q, host %q don't match the arguments", parsed.User.Username(), password, parsed.Hostname())
			}
		})
	}
}

func TestBuildConnectionURLFunction_Validators(t *testing.T) {
	t.Parallel()

	var definition function.DefinitionResponse
	NewBuildConnectionURLFunction().Definition(t.Context(), function.DefinitionRequest{}, &definition)

	for _, parameter := range definition.Definition.Parameters {
		t.Run(parameter.GetName(), func(t *testing.T) {
			t.Parallel()

			switch p := parameter.(type) {
			case function.StringParameter:
				for value, wantErr := range map[string]bool{"": true, "x": false} {
					var messages []string
					for _, v := range p.Validators {
						var resp function.StringParameterValidatorResponse
						v.ValidateParameterString(t.Context(), function.StringParameterValidatorRequest{Value: types.StringValue(value)}, &resp)
						if resp.Error != nil {
							messages = append(messages, resp.Error.Error())
						}
					}
					if (len(messages) > 0) != wantErr {
						t.Errorf("value %q: errors %q, want error %t", value, strings.Join(messages, "; "), wantErr)
					}
				}
			case function.Int64Parameter:
				for value, wantErr := range map[int64]bool{0: true, 1: false, 65535: false, 65536: true} {
					failed := false
					for _, v := range p.Validators {
						var resp function.Int64ParameterValidatorResponse
						v.ValidateParameterInt64(t.Context(), function.Int64ParameterValidatorRequest{Value: types.Int64Value(value)}, &resp)
						failed = failed || resp.Error != nil
					}
					if failed != wantErr {
						t.Errorf("value %d: error %t, want %t", value, failed, wantErr)
					}
				}
			default:
				t.Fatalf("unexpected parameter type %T", parameter)
			}
		})
	}
}

// testQueryParameters builds the variadic query_parameters argument, which the framework passes as a tuple of maps.
func testQueryParameters(queryParameters ...map[string]attr.Value) types.Tuple {
	elementTypes := []attr.Type{}
	elements := []attr.Value{}
	for _, parameters := range queryParameters {
		elementTypes = append(elementTypes, types.MapType{ElemType: types.StringType})
		elements = append(elements, types.MapValueMust(types.StringType, parameters))
	}
	return types.TupleValueMust(elementTypes, elements)
}

func TestBuildConnectionURLFunction_QueryParameters(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		queryParameters []map[string]attr.Value
		wantQuery       string
		wantError       string
		wantPosition    int64
	}{
		"omitted":   {},
		"empty map": {queryParameters: []map[string]attr.Value{{}}},
		"sorted by name": {
			queryParameters: []map[string]attr.Value{{
				"sslmode":          types.StringValue("require"),
				"application_name": types.StringValue("app"),
				"connect_timeout":  types.StringValue("10"),
			}},
			wantQuery: "?application_name=app&connect_timeout=10&sslmode=require",
		},
		"special characters": {
			queryParameters: []map[string]attr.Value{{"options": types.StringValue("-c a=b&c+d#e")}},
			wantQuery:       "?options=-c%20a%3Db%26c%2Bd%23e",
		},
		"empty value is kept": {
			queryParameters: []map[string]attr.Value{{"application_name": types.StringValue("")}},
			wantQuery:       "?application_name=",
		},
		"null value is left out": {
			queryParameters: []map[string]attr.Value{{"sslmode": types.StringValue("require"), "connect_timeout": types.StringNull()}},
			wantQuery:       "?sslmode=require",
		},
		"only null values": {
			queryParameters: []map[string]attr.Value{{"sslmode": types.StringNull()}},
		},
		"empty name": {
			queryParameters: []map[string]attr.Value{{"": types.StringValue("x")}},
			wantError:       "query parameter names must not be empty",
			wantPosition:    5,
		},
		"two maps": {
			queryParameters: []map[string]attr.Value{{}, {}},
			wantError:       "pass at most one map of query parameters",
			wantPosition:    6,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			req := function.RunRequest{Arguments: function.NewArgumentsData([]attr.Value{
				types.StringValue("postgres"), types.StringValue("secret"), types.StringValue("db.example.com"), types.Int64Value(5432),
				types.StringValue("postgres"),
				testQueryParameters(tc.queryParameters...),
			})}
			resp := function.RunResponse{Result: function.NewResultData(types.StringUnknown())}
			NewBuildConnectionURLFunction().Run(t.Context(), req, &resp)

			if tc.wantError != "" {
				if resp.Error == nil || resp.Error.Text != tc.wantError {
					t.Fatalf("error = %v, want %q", resp.Error, tc.wantError)
				}
				if resp.Error.FunctionArgument == nil || *resp.Error.FunctionArgument != tc.wantPosition {
					t.Errorf("error points at argument %v, want %d", resp.Error.FunctionArgument, tc.wantPosition)
				}
				return
			}
			if resp.Error != nil {
				t.Fatalf("unexpected error: %v", resp.Error)
			}
			want := types.StringValue(buildConnectionURL("postgres", "secret", "db.example.com", 5432, "postgres") + tc.wantQuery)
			if got := resp.Result.Value(); !got.Equal(want) {
				t.Errorf("got %s, want %s", got, want)
			}
		})
	}
}
