package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/supabase/terraform-provider-supabase/internal/framework"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ datasource.DataSource = &apiKeysDataSource{}

func NewAPIKeysDataSource() datasource.DataSource {
	d := apiKeysDataSource{}
	d.SetName("apikeys")
	return &d
}

// apiKeysDataSource defines the data source implementation.
type apiKeysDataSource struct {
	framework.DataSourceWithConfigure
}

// APIKeysDataSourceModel describes the data source data model.
type APIKeysDataSourceModel struct {
	ProjectRef     types.String `tfsdk:"project_ref"`
	AnonKey        types.String `tfsdk:"anon_key"`
	ServiceRoleKey types.String `tfsdk:"service_role_key"`
	PublishableKey types.String `tfsdk:"publishable_key"`
	SecretKeys     types.List   `tfsdk:"secret_keys"`
}

func (d *apiKeysDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the API keys of a project: the legacy `anon` and `service_role` keys, a publishable key and the secret keys. " +
			"Use it to hand the keys to other systems, such as an application's environment variables, " +
			"without managing the keys in Terraform. See [API keys](https://supabase.com/docs/guides/api/api-keys).",

		Attributes: map[string]schema.Attribute{
			"project_ref": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the project to read the keys of, for example `abcdefghijklmnopqrst`. " +
					"Find it in the dashboard under **Project Settings** > **General**, or use the `id` of a `supabase_project`.",
				Required: true,
			},
			"anon_key": schema.StringAttribute{
				MarkdownDescription: "The legacy `anon` key. Null when the project has no legacy keys, which is the case for new projects. " +
					"See `legacy_api_keys_enabled` on `supabase_project`.",
				Computed:  true,
				Sensitive: true,
			},
			"service_role_key": schema.StringAttribute{
				MarkdownDescription: "The legacy `service_role` key, which bypasses Row Level Security (RLS). Null when the project has no legacy keys, which is the case for new projects.",
				Computed:            true,
				Sensitive:           true,
			},
			"publishable_key": schema.StringAttribute{
				MarkdownDescription: "A publishable key, safe to use in browsers and apps. Null if the project has none. " +
					"If the project has more than one, only one is returned and which one isn't defined.",
				Computed:  true,
				Sensitive: true,
			},
			"secret_keys": schema.ListNestedAttribute{
				MarkdownDescription: "The project's secret keys, for server-side use. Empty when the project has none.",
				Computed:            true,
				Sensitive:           true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name": schema.StringAttribute{
							MarkdownDescription: "Name of the secret key.",
							Computed:            true,
						},
						"api_key": schema.StringAttribute{
							MarkdownDescription: "The secret key value.",
							Computed:            true,
							Sensitive:           true,
						},
					},
				},
			},
		},
	}
}

func (d *apiKeysDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data APIKeysDataSourceModel

	// Read Terraform configuration data into the model
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := d.Client().V1GetProjectApiKeysWithResponse(ctx, data.ProjectRef.ValueString(), &api.V1GetProjectApiKeysParams{Reveal: new(true)})
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read API keys, got error: %s", err))
		return
	}

	if httpResp.JSON200 == nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read API keys, got status %d: %s", httpResp.StatusCode(), httpResp.Body))
		return
	}

	objectType := types.ObjectType{
		AttrTypes: map[string]attr.Type{
			"name":    types.StringType,
			"api_key": types.StringType,
		},
	}
	var secretKeyObjects []attr.Value

	for _, key := range *httpResp.JSON200 {
		if key.Type.IsSpecified() && !key.Type.IsNull() {
			keyType := key.Type.MustGet()

			switch keyType {
			case api.ApiKeyResponseOutputTypeLegacy:
				if key.Name == "anon" {
					data.AnonKey = NullableToString(key.ApiKey)
				}
				if key.Name == "service_role" {
					data.ServiceRoleKey = NullableToString(key.ApiKey)
				}
			case api.ApiKeyResponseOutputTypePublishable:
				data.PublishableKey = NullableToString(key.ApiKey)
			case api.ApiKeyResponseOutputTypeSecret:
				obj, diags := types.ObjectValue(objectType.AttrTypes, map[string]attr.Value{
					"name":    types.StringValue(key.Name),
					"api_key": NullableToString(key.ApiKey),
				})
				if diags.HasError() {
					resp.Diagnostics.Append(diags...)
					return
				}
				secretKeyObjects = append(secretKeyObjects, obj)
			}
		}
	}

	// Build list directly from object values
	secretKeysList, diags := types.ListValue(objectType, secretKeyObjects)
	if diags.HasError() {
		resp.Diagnostics.Append(diags...)
		return
	}
	data.SecretKeys = secretKeysList

	tflog.Trace(ctx, "read API keys")

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
