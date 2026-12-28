package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/oapi-codegen/nullable"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/internal/client"
	"github.com/supabase/terraform-provider-supabase/internal/errs"
	"github.com/supabase/terraform-provider-supabase/internal/framework"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                = &apiKeyResource{}
	_ resource.ResourceWithImportState = &apiKeyResource{}
	_ resource.ResourceWithIdentity    = &apiKeyResource{}
)

func NewApiKeyResource() resource.Resource {
	return framework.NewResourceWithIdentity(&apiKeyResource{}, "apikey",
		framework.WithIdentityAttribute("id", "UUID of the key, as shown by supabase projects api-keys.", framework.IdentityTypeNameString, true),
		framework.WithIdentityAttribute("project_ref", "Reference ID of the project the key belongs to.", framework.IdentityTypeNameString, true),
		framework.WithClientImporter(func(c client.ClientFunc) framework.CustomImporter {
			return &apiKeyImporter{client: c}
		}),
	)
}

// apiKeyResource defines the resource implementation.
type apiKeyResource struct {
	framework.ResourceWithConfigure
	framework.WithIdentity
}

var secretJwtTemplateAttrTypes = map[string]attr.Type{
	"role": types.StringType,
}

type ApiKeyDatabaseModel struct {
	Id                types.String `tfsdk:"id"`
	ProjectRef        types.String `tfsdk:"project_ref"`
	ApiKey            types.String `tfsdk:"api_key"`
	SecretJwtTemplate types.Object `tfsdk:"secret_jwt_template"`
	Name              types.String `tfsdk:"name"`
	Type              types.String `tfsdk:"type"`
	Description       types.String `tfsdk:"description"`
}

func (m ApiKeyDatabaseModel) AttributeTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"role": types.StringType,
	}
}

// ApiKeyResourceModel describes the resource data model.
type ApiKeyResourceModel struct {
	ProjectRef        types.String `tfsdk:"project_ref"`
	Name              types.String `tfsdk:"name"`
	Description       types.String `tfsdk:"description"`
	Type              types.String `tfsdk:"type"`
	ApiKey            types.String `tfsdk:"api_key"`
	SecretJwtTemplate types.Object `tfsdk:"secret_jwt_template"`
	Id                types.String `tfsdk:"id"`
}

func (r *apiKeyResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates and manages an API key for a Supabase project. " +
			"Use a `secret` key in server-side code, where it has elevated privileges and bypasses Row Level Security (RLS), " +
			"and a `publishable` key in browsers and apps, where RLS applies. " +
			"See [API keys](https://supabase.com/docs/guides/api/api-keys). " +
			"This resource manages publishable and secret keys. To turn the legacy `anon` and `service_role` keys on or off, " +
			"use `legacy_api_keys_enabled` on `supabase_project`.",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "UUID of the key, as shown by `supabase projects api-keys`. It isn't the key value, which is `api_key`. It can be used in the import ID.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"project_ref": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the project the key belongs to, for example `abcdefghijklmnopqrst`. " +
					"Find it in the dashboard under **Project Settings** > **General**, or use the `id` of a `supabase_project`. " +
					"Changing it replaces the key.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the API key: 4 to 64 characters, made of lowercase letters, digits " +
					"and underscores, starting with a letter or an underscore. " +
					"`anon` and `service_role` are reserved for the legacy keys. Changing the name renames the key in place.",
				Required: true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(4, 64),
					stringvalidator.RegexMatches(
						regexp.MustCompile(`^[a-z_][a-z0-9_]+$`),
						"Name must start with a lowercase letter or an underscore, followed only by lowercase alphanumeric characters or underscore",
					),
					stringvalidator.NoneOf("anon", "service_role"),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Free-text description of what the key is for. Changing it updates the key in place.",
				Optional:            true,
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "Type of the API key: `secret` for server-side use, or `publishable` " +
					"for use in browsers and apps. New keys are `secret` when `type` is not set. " +
					"Changing `type` replaces the key; removing it from the configuration keeps the current type.",
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					stringvalidator.OneOf(string(api.CreateApiKeyBodyTypeSecret), string(api.CreateApiKeyBodyTypePublishable)),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					// Only a configured type replaces the key, so removing `type` from the config keeps the key.
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"api_key": schema.StringAttribute{
				MarkdownDescription: "The key value, to give to your application, for example in an environment variable. " +
					"Secret keys start with `sb_secret_` and publishable keys with `sb_publishable_`. " +
					"Treat a secret key like a password.",
				Computed:  true,
				Sensitive: true,
				PlanModifiers: []planmodifier.String{
					// The key value never changes for the life of a key.
					stringplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"secret_jwt_template": schema.SingleNestedAttribute{
				MarkdownDescription: "How the key authenticates to the project's services. Set by Supabase and read-only.",
				Computed:            true,
				PlanModifiers: []planmodifier.Object{
					objectplanmodifier.UseStateForUnknown(),
				},
				Attributes: map[string]schema.Attribute{
					"role": schema.StringAttribute{
						MarkdownDescription: "Postgres role the key acts as: `service_role` for secret keys. Null for publishable keys.",
						Computed:            true,
					},
				},
			},
		},
	}
}

func (r *apiKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ApiKeyResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(createApiKey(ctx, &data, r.Client())...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Write logs using the tflog package
	// Documentation: https://terraform.io/plugin/log
	tflog.Trace(ctx, "created a resource")

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	resp.Diagnostics.Append(r.SetIdentity(ctx, resp.State, resp.Identity)...)
}

func (r *apiKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ApiKeyResourceModel

	// Read Terraform configuration data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// State written before the resource had an identity doesn't have one, and Terraform needs it even if the key is gone.
	resp.Diagnostics.Append(r.SetIdentity(ctx, req.State, resp.Identity)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := readApiKeyDatabase(ctx, &data, r.Client())
	if errs.NotFound(err) {
		tflog.Info(ctx, "api key not found. Removing from state.")
		resp.State.RemoveResource(ctx)
		return
	}

	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	resp.Diagnostics.Append(r.SetIdentity(ctx, resp.State, resp.Identity)...)
}

func (r *apiKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data ApiKeyResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(updateApiKey(ctx, &data, r.Client())...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	resp.Diagnostics.Append(r.SetIdentity(ctx, resp.State, resp.Identity)...)
}

type apiKeyImporter struct {
	client client.ClientFunc
}

func (a *apiKeyImporter) Import(ctx context.Context, id string) (map[string]any, diag.Diagnostics) {
	var diags diag.Diagnostics

	projectRef, apiKeyID, d := resolveAPIKeyImportID(ctx, a.client(), id)
	diags.Append(d)
	if diags.HasError() {
		return nil, diags
	}

	result := map[string]any{
		"project_ref": projectRef,
		"id":          apiKeyID,
	}

	return result, diags
}

func resolveAPIKeyImportID(ctx context.Context, client *api.ClientWithResponses, importID string) (projectRef, apiKeyID string, _ diag.Diagnostic) {
	parts := strings.Split(importID, "/")
	switch len(parts) {
	case 3:
		projectRef, keyName, keyType := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
		apiKeyID, diag := importAPIKeyByNameAndType(ctx, client, projectRef, keyName, keyType)
		return projectRef, apiKeyID, diag
	case 2:
		projectRef, keyRef := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		apiKeyID, diag := importAPIKeyByNameOrID(ctx, client, projectRef, keyRef)
		return projectRef, apiKeyID, diag
	default:
		return "", "", diag.NewErrorDiagnostic(
			"Unexpected Import Identifier",
			`This resource supports multiple identifier formats.

Provide a project reference and the name of the API key.
Example: myprojectref/myprojectkey

If multiple keys in the project use the same name, a type of key to import must also be provided.
Example: myprojectref/myprojectkey/publishable or myprojectref/myprojectkey/secret

Alternatively, a project reference and a UUID of the API key can be used.
Example: myprojectref/00000000-0000-0000-0000-000000000000`,
		)
	}
}

func importAPIKeyByNameOrID(ctx context.Context, client *api.ClientWithResponses, projectRef, keyRef string) (string, diag.Diagnostic) {
	if projectRef == "" || keyRef == "" {
		return "", diag.NewErrorDiagnostic(
			"Unexpected Import Identifier",
			`Both project_ref and api_key_name must be provided when importing.
Example: myprojectref/myprojectkey

Alternatively, a project_ref and api_key_id can be specified.
Example: myprojectref/00000000-0000-0000-0000-000000000000`,
		)
	}

	if uuid.Validate(keyRef) == nil {
		return keyRef, nil
	}

	httpResp, err := client.V1GetProjectApiKeysWithResponse(ctx, projectRef, &api.V1GetProjectApiKeysParams{})
	if err != nil {
		msg := fmt.Sprintf("Unable to read api keys, got error: %s", err)
		return "", diag.NewErrorDiagnostic("Client Error", msg)
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read api keys, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return "", diag.NewErrorDiagnostic("Client Error", msg)
	}

	foundKeyID := ""
	foundLegacy := false
	keyRef = strings.ToLower(keyRef)
	for _, val := range *httpResp.JSON200 {
		if !val.Id.IsSpecified() || val.Id.IsNull() {
			continue
		}
		if keyRef != val.Name {
			continue
		}
		// Legacy keys can't be managed by this resource, so they never match.
		if val.Type.IsSpecified() && !val.Type.IsNull() && val.Type.MustGet() == api.ApiKeyResponseTypeLegacy {
			foundLegacy = true
			continue
		}

		if foundKeyID != "" {
			return "", diag.NewErrorDiagnostic(
				"Ambiguous Import Identifier",
				`Found multiple keys in the project that match the provided import identifier.
Please use a more specific identifier like myprojectref/mykeyname/type or myprojectref/00000000-0000-0000-0000-000000000000`,
			)
		}

		foundKeyID = val.Id.MustGet()
	}

	if foundKeyID == "" && foundLegacy {
		return "", diag.NewErrorDiagnostic(
			"Legacy API Key",
			"The `anon` and `service_role` legacy API keys can't be managed with supabase_apikey. "+
				"Use legacy_api_keys_enabled on supabase_project to turn them on or off, and the supabase_apikeys data source to read them.",
		)
	}

	if foundKeyID == "" {
		return "", diag.NewErrorDiagnostic(
			"Import Error",
			"Did not find a key matching the provided identifier.",
		)
	}

	return foundKeyID, nil
}

func importAPIKeyByNameAndType(ctx context.Context, client *api.ClientWithResponses, projectRef, keyName, keyType string) (string, diag.Diagnostic) {
	if projectRef == "" || keyName == "" || keyType == "" {
		return "", diag.NewErrorDiagnostic(
			"Unexpected Import Identifier",
			"Both project_ref, api_key_name, and api_key_type must be provided when importing. Example: myprojectref/key-name/publishable",
		)
	}

	apiKeyType := api.ApiKeyResponseType(keyType)
	switch apiKeyType {
	case api.ApiKeyResponseTypePublishable, api.ApiKeyResponseTypeSecret:
	default:
		return "", diag.NewErrorDiagnostic(
			"Unexpected Import Identifier",
			fmt.Sprintf("Unexpected API key type provided: `%s`. Must be either publishable or secret.", keyType),
		)
	}

	httpResp, err := client.V1GetProjectApiKeysWithResponse(ctx, projectRef, &api.V1GetProjectApiKeysParams{})
	if err != nil {
		msg := fmt.Sprintf("Unable to read api keys, got error: %s", err)
		return "", diag.NewErrorDiagnostic("Client Error", msg)
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read api keys, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return "", diag.NewErrorDiagnostic("Client Error", msg)
	}

	keyName = strings.ToLower(keyName)
	for _, val := range *httpResp.JSON200 {
		if !val.Type.IsSpecified() || val.Type.IsNull() {
			continue
		}
		if !val.Id.IsSpecified() || val.Id.IsNull() {
			continue
		}

		respType := val.Type.MustGet()
		if respType != apiKeyType {
			continue
		}

		// key names in the response are always lowercase, enforced API side
		if val.Name != keyName {
			continue
		}

		return val.Id.MustGet(), nil
	}

	return "", diag.NewErrorDiagnostic("Import Error", "Specified API key wasn't found in the project.")
}

func (r *apiKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ApiKeyResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := deleteApiKey(ctx, &data, r.Client())
	if errs.NotFound(err) {
		return
	}

	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}
}

// readApiKeyDatabase refreshes state from the API. It returns an errs.NotFoundErr when the key no longer exists.
func readApiKeyDatabase(ctx context.Context, state *ApiKeyResourceModel, client *api.ClientWithResponses) error {
	// An import by identity can set any ID.
	keyID, err := uuid.Parse(state.Id.ValueString())
	if err != nil {
		return fmt.Errorf("unable to read api key, the id %q is not a UUID: %w", state.Id.ValueString(), err)
	}

	httpResp, err := client.V1GetProjectApiKeyWithResponse(ctx, state.ProjectRef.ValueString(), keyID, &api.V1GetProjectApiKeyParams{Reveal: new(true)})
	if err != nil {
		return fmt.Errorf("unable to read api key, got error: %w", err)
	}
	if httpResp.StatusCode() == http.StatusNotFound {
		return errs.NewNotFoundErr("api key", state.Id.ValueString())
	}
	if httpResp.JSON200 == nil {
		return fmt.Errorf("unable to read api key, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}

	return setApiKeyState(state, httpResp.JSON200)
}

// setApiKeyState fills every attribute of a key, other than project_ref, from an API response.
func setApiKeyState(state *ApiKeyResourceModel, key *api.ApiKeyResponse) error {
	idValue := NullableToString(key.Id)
	apiKeyValue := NullableToString(key.ApiKey)
	typeValue := NullableToString(key.Type)
	descriptionValue := NullableToString(key.Description)

	database := ApiKeyDatabaseModel{
		Id:          idValue,
		ApiKey:      apiKeyValue,
		Name:        types.StringValue(key.Name),
		Type:        typeValue,
		Description: descriptionValue,
	}

	var secretJwtTemplate types.Object
	if key.SecretJwtTemplate.IsSpecified() && !key.SecretJwtTemplate.IsNull() {
		templateMap := key.SecretJwtTemplate.MustGet()
		roleValue := ""
		if role, ok := templateMap["role"].(string); ok {
			roleValue = role
		}
		obj, diags := types.ObjectValue(secretJwtTemplateAttrTypes, map[string]attr.Value{
			"role": types.StringValue(roleValue),
		})
		if diags.HasError() {
			return fmt.Errorf("unable to parse the api key's JWT template, got error: %v", diags)
		}
		secretJwtTemplate = obj
	} else {
		obj, diags := types.ObjectValue(secretJwtTemplateAttrTypes, map[string]attr.Value{
			"role": types.StringNull(),
		})
		if diags.HasError() {
			return fmt.Errorf("unable to parse the api key's JWT template, got error: %v", diags)
		}
		secretJwtTemplate = obj
	}

	database.SecretJwtTemplate = secretJwtTemplate
	state.Id = database.Id
	state.ApiKey = database.ApiKey
	state.Name = database.Name
	state.Type = database.Type
	state.Description = database.Description
	state.SecretJwtTemplate = database.SecretJwtTemplate
	return nil
}

func createApiKey(ctx context.Context, plan *ApiKeyResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	keyType := api.CreateApiKeyBodyTypeSecret
	if plan.Type.ValueString() == string(api.CreateApiKeyBodyTypePublishable) {
		keyType = api.CreateApiKeyBodyTypePublishable
	}

	httpResp, err := client.V1CreateProjectApiKeyWithResponse(ctx, plan.ProjectRef.ValueString(), &api.V1CreateProjectApiKeyParams{Reveal: new(true)}, api.CreateApiKeyBody{
		Name:              plan.Name.ValueString(),
		Type:              keyType,
		Description:       nullableDescription(plan.Description),
		SecretJwtTemplate: secretJwtTemplateFor(string(keyType)),
	})
	if err != nil {
		msg := fmt.Sprintf("Unable to create apiKey, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON201 == nil {
		msg := fmt.Sprintf("Unable to create apiKey, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	// A key without an ID can't be read or deleted later.
	if NullableToString(httpResp.JSON201.Id).IsNull() {
		msg := fmt.Sprintf("Unable to create apiKey, the response has no id (status %d)", httpResp.StatusCode())
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if err := setApiKeyState(plan, httpResp.JSON201); err != nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", err.Error())}
	}
	return nil
}

// secretJwtTemplateFor returns the JWT template to send for a key of the given type. Only secret keys have one.
func secretJwtTemplateFor(keyType string) nullable.Nullable[map[string]any] {
	if keyType == string(api.CreateApiKeyBodyTypeSecret) {
		return nullable.NewNullableWithValue(map[string]any{"role": "service_role"})
	}
	return nullable.Nullable[map[string]any]{}
}

// updateApiKey leaves the JWT template out of the request, so the API keeps the key's current one. Sending a
// template would replace it, for example rebinding a key with a custom role to service_role.
func updateApiKey(ctx context.Context, plan *ApiKeyResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	httpResp, err := client.V1UpdateProjectApiKeyWithResponse(ctx, plan.ProjectRef.ValueString(), uuid.MustParse(plan.Id.ValueString()), &api.V1UpdateProjectApiKeyParams{Reveal: new(true)}, api.UpdateApiKeyBody{
		Name:        plan.Name.ValueStringPointer(),
		Description: nullableDescription(plan.Description),
	})
	if err != nil {
		msg := fmt.Sprintf("Unable to update apiKey, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to update apiKey, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	// The planned values stay, even if the key was changed outside Terraform after planning, and the next refresh
	// picks that up. The key value is only unknown when the state didn't have one.
	if plan.ApiKey.IsUnknown() {
		plan.ApiKey = NullableToString(httpResp.JSON200.ApiKey)
	}
	return nil
}

// nullableDescription sends a missing description as null: the API keeps a description that's left out of an update.
func nullableDescription(description types.String) nullable.Nullable[string] {
	if description.IsNull() || description.IsUnknown() {
		return nullable.NewNullNullable[string]()
	}
	return nullable.NewNullableWithValue(description.ValueString())
}

func deleteApiKey(ctx context.Context, state *ApiKeyResourceModel, client *api.ClientWithResponses) error {
	httpResp, err := client.V1DeleteProjectApiKeyWithResponse(ctx, state.ProjectRef.ValueString(), uuid.MustParse(state.Id.ValueString()), &api.V1DeleteProjectApiKeyParams{Reveal: new(true)})
	if err != nil {
		return fmt.Errorf("unable to delete apiKey, got error: %w", err)
	}

	if httpResp.StatusCode() == http.StatusNotFound {
		return errs.NewNotFoundErr("apikey", fmt.Sprintf("%s/%s", state.ProjectRef.ValueString(), state.Id.ValueString()))
	}

	if httpResp.StatusCode() != http.StatusOK {
		return fmt.Errorf("unable to delete apiKey, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}

	return nil
}
