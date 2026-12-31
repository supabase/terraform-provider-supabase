package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/internal/client"
)

// Ensure SupabaseProvider satisfies various provider interfaces.
var (
	_ provider.Provider                       = &SupabaseProvider{}
	_ provider.ProviderWithEphemeralResources = &SupabaseProvider{}
	_ provider.ProviderWithFunctions          = &SupabaseProvider{}
)

// SupabaseProvider defines the provider implementation.
type SupabaseProvider struct {
	// version is set to the provider version on release, "dev" when the
	// provider is built and ran locally, and "test" when running acceptance
	// testing.
	version        string
	baseHTTPClient *http.Client
	// registry supplies the resources, data sources, ephemeral resources and functions. It defaults to the
	// generated registry when nil.
	registry Registry
}

func (p *SupabaseProvider) getRegistry() Registry {
	if p.registry == nil {
		return generatedRegistry{}
	}
	return p.registry
}

// SupabaseProviderModel describes the provider data model.
type SupabaseProviderModel struct {
	Endpoint    types.String `tfsdk:"endpoint"`
	AccessToken types.String `tfsdk:"access_token"`
}

const defaultApiEndpoint = client.DefaultAPIEndpoint

func (p *SupabaseProvider) Metadata(ctx context.Context, req provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "supabase"
	resp.Version = p.version
}

func (p *SupabaseProvider) Schema(ctx context.Context, req provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "Supabase API endpoint. Can also be set via the `SUPABASE_API_ENDPOINT` " +
					"environment variable. If neither is set, defaults to `https://api.supabase.com`. " +
					"When both are specified, the provider configuration takes precedence over the environment variable.",
				Optional: true,
			},
			"access_token": schema.StringAttribute{
				MarkdownDescription: "Supabase access token. Can also be set via the `SUPABASE_ACCESS_TOKEN` " +
					"environment variable. When both are specified, the provider configuration takes precedence " +
					"over the environment variable. Generate a token from the " +
					"[Supabase Dashboard](https://supabase.com/dashboard/account/tokens).",
				Optional:  true,
				Sensitive: true,
			},
		},
	}
}

func (p *SupabaseProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var data SupabaseProviderModel

	tflog.Debug(ctx, "supabase_provider configure")

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	// Configuration values are now available.

	apiEndpoint, diags := resolveEndpoint(data.Endpoint, os.Getenv(client.EndpointEnvVar))
	resp.Diagnostics.Append(diags...)
	// Intentionally not returning here so Terraform can also evaluate access_token errors.
	accessToken, diags := resolveAccessToken(data.AccessToken, os.Getenv(client.AccessTokenEnvVar))
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Terraform core reports its version at configure time. Capture it here:
	// the request editor's own "req" parameter shadows the ConfigureRequest.
	userAgent := userAgentValue(p.version, req.TerraformVersion)
	clientInfo := clientInfoValue(p.version, req.TerraformVersion)

	client, err := api.NewClientWithResponses(
		apiEndpoint,
		api.WithHTTPClient(client.NewRetryableClient(p.baseHTTPClient)),
		api.WithRequestEditorFn(func(ctx context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+accessToken)
			req.Header.Set("User-Agent", userAgent)
			req.Header.Set("X-Client-Info", clientInfo)
			return nil
		}),
	)
	if err != nil {
		tflog.Error(ctx, "NewClientWithResponses Error: "+err.Error())
		resp.Diagnostics.AddError(
			"NewClientWithResponses Failed, API is not usable.",
			err.Error(),
		)
	}

	if resp.Diagnostics.HasError() {
		return
	}

	resp.DataSourceData = client
	resp.ResourceData = client
	resp.EphemeralResourceData = client
}

// resolveEndpoint returns the API endpoint from the provider config, then env (the value of SUPABASE_API_ENDPOINT), then the default.
func resolveEndpoint(config types.String, env string) (string, diag.Diagnostics) {
	var diags diag.Diagnostics

	if config.IsUnknown() {
		diags.AddAttributeError(
			path.Root("endpoint"),
			"Unknown Supabase API Endpoint",
			"The provider cannot create the Supabase API client as there is an unknown configuration value for the Supabase API endpoint. "+
				"Either target apply the source of the value first, set the value statically in the configuration, use the SUPABASE_API_ENDPOINT environment variable"+
				", or use none of these options to let the endpoint default to https://api.supabase.com",
		)
		return "", diags
	}

	endpoint := env
	if !config.IsNull() {
		endpoint = config.ValueString()
	}
	if endpoint == "" {
		return defaultApiEndpoint, diags
	}

	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		diags.AddAttributeError(
			path.Root("endpoint"),
			"Invalid Supabase API Endpoint",
			"The endpoint cannot be only whitespace.",
		)
		return "", diags
	}

	// Validate URL structure, scheme, host, queries, fragments, and ports.
	u, err := url.Parse(endpoint)
	invalid := err != nil ||
		(u.Scheme != "https" && u.Scheme != "http") ||
		u.Hostname() == "" ||
		u.RawQuery != "" || u.ForceQuery ||
		strings.Contains(endpoint, "#") ||
		strings.HasSuffix(u.Host, ":")

	if !invalid {
		if portText := u.Port(); portText != "" {
			port, portErr := strconv.Atoi(portText)
			invalid = portErr != nil || port < 1 || port > 65535
		}
	}

	if invalid {
		diags.AddAttributeError(
			path.Root("endpoint"),
			"Invalid Supabase API Endpoint",
			fmt.Sprintf("The endpoint %q is not a valid Supabase API endpoint. Use a fully-qualified HTTP or HTTPS URL with a hostname, no query or fragment, and, if specified, a port from 1 to 65535.", endpoint),
		)
		return "", diags
	}

	return endpoint, diags
}

// resolveAccessToken returns the access token from the provider config, then env
// (the value of SUPABASE_ACCESS_TOKEN), with surrounding whitespace removed. A
// token is required.
func resolveAccessToken(config types.String, env string) (string, diag.Diagnostics) {
	var diags diag.Diagnostics

	if config.IsUnknown() {
		diags.AddAttributeError(
			path.Root("access_token"),
			"Unknown Supabase API Access Token",
			"The provider cannot create the Supabase API client as there is an unknown configuration value for the Supabase API access token. "+
				"Either target apply the source of the value first, set the value statically in the configuration, or use the SUPABASE_ACCESS_TOKEN environment variable.",
		)
		return "", diags
	}
	token := env
	if !config.IsNull() {
		token = config.ValueString()
	}
	token = strings.TrimSpace(token)
	if token == "" {
		diags.AddAttributeError(path.Root("access_token"),
			"Missing Supabase API Access Token",
			"Set the access token using either the access_token parameter or the SUPABASE_ACCESS_TOKEN environment variable")
	}

	return token, diags
}

func (p *SupabaseProvider) Resources(ctx context.Context) []func() resource.Resource {
	tflog.Debug(ctx, "supabase_provider returning resources")
	return p.getRegistry().Resources()
}

func (p *SupabaseProvider) DataSources(ctx context.Context) []func() datasource.DataSource {
	tflog.Debug(ctx, "supabase_provider returning data sources")
	return p.getRegistry().DataSources()
}

func (p *SupabaseProvider) EphemeralResources(ctx context.Context) []func() ephemeral.EphemeralResource {
	tflog.Debug(ctx, "supabase_provider returning ephemeral resources")
	return p.getRegistry().EphemeralResources()
}

func (p *SupabaseProvider) Functions(ctx context.Context) []func() function.Function {
	tflog.Debug(ctx, "supabase_provider returning functions")
	return p.getRegistry().Functions()
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &SupabaseProvider{
			version: version,
		}
	}
}
