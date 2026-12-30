package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/internal/errs"
	"github.com/supabase/terraform-provider-supabase/internal/framework"
	"github.com/supabase/terraform-provider-supabase/internal/retry"
	"github.com/supabase/terraform-provider-supabase/internal/validators"
	"github.com/supabase/terraform-provider-supabase/internal/wait"
)

const (
	// projectNotReadyForDeletionMessage is the API error text, in all its variants, returned when a project can't be deleted yet.
	projectNotReadyForDeletionMessage = "not ready for deletion"

	// missingPermissionMessage is the API error text, in all its variants, returned when the API rejects a request
	// because a permission it needs hasn't taken effect yet. It goes away when the request is sent again.
	missingPermissionMessage = "missing required permission"

	// permissionRetryTimeout is how long a delete without force_destroy is retried after a missing permission error.
	permissionRetryTimeout = time.Minute

	// connectionTerminatedMessage is the API error text returned when the API loses its connection to the project
	// database while changing it.
	connectionTerminatedMessage = "connection terminated unexpectedly"

	// databasePasswordRetryTimeout is how long a database password update is retried after the connection drops.
	databasePasswordRetryTimeout = time.Minute
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                = &projectResource{}
	_ resource.ResourceWithImportState = &projectResource{}
	_ resource.ResourceWithModifyPlan  = &projectResource{}
)

func NewProjectResource() resource.Resource {
	r := projectResource{}
	r.SetName("project")
	r.SetDefaultCreateTimeout(30*time.Minute, "How long to wait for the new project to become active.")
	r.SetDefaultUpdateTimeout(10*time.Minute, "Only used when `instance_size` changes: how long to wait for the project to become active again.")
	r.SetDefaultDeleteTimeout(10*time.Minute, "Only used when `force_destroy` is `true`: how long to keep retrying the delete.")
	return &r
}

// projectResource defines the resource implementation.
type projectResource struct {
	framework.ResourceWithConfigure
	framework.WithTimeouts
}

// ProjectResourceModel describes the resource data model.
type ProjectResourceModel struct {
	OrganizationId            types.String   `tfsdk:"organization_id"`
	Name                      types.String   `tfsdk:"name"`
	DatabasePassword          types.String   `tfsdk:"database_password"`
	DatabasePasswordWo        types.String   `tfsdk:"database_password_wo"`
	DatabasePasswordWoVersion types.Int64    `tfsdk:"database_password_wo_version"`
	ForceDestroy              types.Bool     `tfsdk:"force_destroy"`
	Region                    types.String   `tfsdk:"region"`
	InstanceSize              types.String   `tfsdk:"instance_size"`
	Id                        types.String   `tfsdk:"id"`
	LegacyApiKeysEnabled      types.Bool     `tfsdk:"legacy_api_keys_enabled"`
	Timeouts                  timeouts.Value `tfsdk:"timeouts"`
}

func (r *projectResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates and manages a Supabase project: a dedicated Postgres database with its API, Auth, Storage and Realtime services. " +
			"Creating a project waits until it's active. " +
			"Destroying the project permanently deletes its database and everything stored in it.\n\n" +
			"~> **Note:** `database_password` is stored in Terraform state in plaintext. " +
			"Use `database_password_wo` to keep the password out of state. " +
			"See [Sensitive data in state](https://developer.hashicorp.com/terraform/language/state/sensitive-data).",

		Blocks: map[string]schema.Block{
			"timeouts": r.TimeoutsBlock(ctx),
		},
		Attributes: map[string]schema.Attribute{
			"organization_id": schema.StringAttribute{
				MarkdownDescription: "Slug of the organization that owns the project, the short identifier after `/org/` in the Supabase dashboard URL " +
					"(also shown under **Organization Settings**). Changing it replaces the project: Terraform deletes the existing project, including its database, and creates a new one.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the project, as shown in the dashboard. Changing it renames the project in place.",
				Required:            true,
				// The API trims whitespace from the name, so allowing it would fail the apply with an inconsistent result.
				Validators: []validator.String{
					validators.NoSurroundingWhitespace(),
				},
			},
			"database_password": schema.StringAttribute{
				MarkdownDescription: "Password for the project database. Must be at least 4 characters. Use a long, random value. " +
					"Exactly one of `database_password` or `database_password_wo` must be set. " +
					"Prefer `database_password_wo`, which keeps the password out of state. " +
					"Changing it updates the database password in place.",
				Optional:  true,
				Sensitive: true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(4),
					stringvalidator.ExactlyOneOf(path.MatchRoot("database_password_wo")),
					stringvalidator.PreferWriteOnlyAttribute(path.MatchRoot("database_password_wo")),
				},
			},
			"database_password_wo": schema.StringAttribute{
				MarkdownDescription: "Write-only password for the project database. Must be at least 4 characters. " +
					"Exactly one of `database_password` or `database_password_wo` must be set. Unlike `database_password`, " +
					"this value is never stored in Terraform state. Pair it with `database_password_wo_version`, " +
					"which is what triggers a rotation. " +
					"Read the password from a secret manager, for example with an ephemeral resource, and save generated passwords there so clients can retrieve them.",
				Optional:  true,
				Sensitive: true,
				WriteOnly: true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(4),
					stringvalidator.AlsoRequires(path.MatchRoot("database_password_wo_version")),
				},
			},
			"database_password_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Version counter for `database_password_wo`. Increment it to rotate the database password. " +
					"A write-only value is absent from state, so this counter is what the provider compares to detect a rotation. " +
					"Switching from `database_password` or applying write-only configuration after import sends the configured " +
					"password to the API on the next apply. Use the existing password to avoid disrupting clients.",
				Optional: true,
				Validators: []validator.Int64{
					int64validator.AlsoRequires(path.MatchRoot("database_password_wo")),
				},
			},
			"force_destroy": schema.BoolAttribute{
				MarkdownDescription: "When `true`, destroying a project that was recently created, restored, restarted or paused " +
					"makes Terraform retry the delete until the API accepts it (up to the `delete` timeout). " +
					"Defaults to `false`, in which case destroy fails until the project is ready.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"region": schema.StringAttribute{
				MarkdownDescription: "Region where the project's database runs, for example `us-east-1`. " +
					"See [Regions](https://supabase.com/docs/guides/platform/regions) for the regions Supabase offers. " +
					"A code that isn't on that list, such as `us-east1`, fails at plan time. " +
					"Changing it replaces the project: Terraform deletes the existing project, including its database, and creates a new one.",
				Required: true,
				Validators: []validator.String{
					validators.Region(),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"instance_size": schema.StringAttribute{
				MarkdownDescription: "Compute size of the project's database, which sets its CPU and memory. " +
					"One of `nano`, `micro`, `small`, `medium`, `large`, `xlarge`, `2xlarge`, `4xlarge`, `8xlarge`, `12xlarge`, `16xlarge`, " +
					"`24xlarge`, `24xlarge_optimized_memory`, `24xlarge_optimized_cpu`, `24xlarge_high_memory`, " +
					"`48xlarge`, `48xlarge_optimized_memory`, `48xlarge_optimized_cpu` or `48xlarge_high_memory`. " +
					"If you leave it out, Supabase chooses the size when it creates the project and the attribute reports it. " +
					"Changing it resizes the project in place. A project with no compute add-on reports `nano`.\n\n" +
					"-> **Plan requirements:** `nano` is the Free plan size and can only be set when a project is created. Paid plans can't create `nano` projects, and an existing project can't be resized to `nano`. Choose `micro` or larger. See [Compute and disk](https://supabase.com/docs/guides/platform/compute-and-disk).",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
				Validators: []validator.String{
					stringvalidator.OneOf(
						string(api.V1CreateProjectBodyDesiredInstanceSizeLarge),
						string(api.V1CreateProjectBodyDesiredInstanceSizeMedium),
						string(api.V1CreateProjectBodyDesiredInstanceSizeMicro),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN12xlarge),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN16xlarge),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN24xlarge),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN24xlargeHighMemory),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN24xlargeOptimizedCpu),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN24xlargeOptimizedMemory),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN2xlarge),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN48xlarge),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN48xlargeHighMemory),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN48xlargeOptimizedCpu),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN48xlargeOptimizedMemory),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN4xlarge),
						string(api.V1CreateProjectBodyDesiredInstanceSizeN8xlarge),
						string(api.V1CreateProjectBodyDesiredInstanceSizeNano),
						string(api.V1CreateProjectBodyDesiredInstanceSizeSmall),
						string(api.V1CreateProjectBodyDesiredInstanceSizeXlarge),
					),
				},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the project, a 20-character identifier such as `abcdefghijklmnopqrst`. " +
					"Pass it as `project_ref` to other resources and data sources. It's also the ID to import an existing project with.",
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"legacy_api_keys_enabled": schema.BoolAttribute{
				MarkdownDescription: "Whether the legacy `anon` and `service_role` JWT-based API keys are enabled. " +
					"Supabase no longer recommends them: see [why](https://supabase.com/docs/guides/api/api-keys#why-are-anon-and-servicerole-jwt-based-keys-no-longer-recommended). " +
					"Use `supabase_apikey` to manage publishable and secret keys instead. " +
					"New projects start with the legacy keys disabled, and due to an API limitation you can't set this to `false` when creating a project.",
				DeprecationMessage: "Deprecated. This field will be removed once the transition to publishable and secret keys is complete.",
				Optional:           true,
				Computed:           true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

// ModifyPlan rejects legacy_api_keys_enabled = false when creating a project.
//
// New projects start with the legacy API keys disabled, and the update endpoint rejects a request
// that wouldn't change anything. Without this check the create fails after the project exists, and
// Terraform keeps the new project in state, tainted.
func (r *projectResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// A create has no prior state, and a destroy has no planned state.
	if !req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	var legacyKeysEnabled types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("legacy_api_keys_enabled"), &legacyKeysEnabled)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if legacyKeysEnabled.IsNull() || legacyKeysEnabled.IsUnknown() || legacyKeysEnabled.ValueBool() {
		return
	}

	resp.Diagnostics.AddAttributeError(
		path.Root("legacy_api_keys_enabled"),
		"Legacy API Keys Are Already Disabled",
		"New projects start with the legacy anon and service_role API keys disabled, and due to an API limitation legacy_api_keys_enabled can't be set to false when creating a project. "+
			"Remove the attribute, or set it to true to enable the legacy keys.",
	)
}

func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ProjectResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createTimeout, diags := r.CreateTimeout(ctx, data.Timeouts)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	dbPass, diags := resolveDatabasePassword(ctx, req.Config, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Trace(ctx, "create project")
	resp.Diagnostics.Append(createProject(ctx, &data, r.Client(), dbPass)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// set so resource is properly tainted if next steps fail
	resp.State.SetAttribute(ctx, path.Root("id"), data.Id.ValueString())

	// Wait for project to be fully provisioned
	resp.Diagnostics.Append(wait.ProjectActive(ctx, data.Id.ValueString(), r.Client(), createTimeout)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !data.LegacyApiKeysEnabled.IsNull() && !data.LegacyApiKeysEnabled.IsUnknown() {
		resp.Diagnostics.Append(updateLegacyAPIKeysEnabled(ctx, &data, r.Client())...)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	tflog.Trace(ctx, "read up to date project")
	if err := readProject(ctx, &data, r.Client()); err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *projectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ProjectResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Trace(ctx, "read project")

	err := readProject(ctx, &data, r.Client())
	if errs.NotFound(err) {
		tflog.Info(ctx, "project not found. Removing from state.")
		resp.State.RemoveResource(ctx)
		return
	}

	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	// The API doesn't return force_destroy, so it's null after an import or an upgrade from a version without it. Set
	// the default here, or the next plan shows it as a change.
	if data.ForceDestroy.IsNull() {
		data.ForceDestroy = types.BoolValue(false)
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ProjectResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	updateTimeout, diags := r.UpdateTimeout(ctx, plan.Timeouts)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// required attributes
	if !plan.Name.Equal(state.Name) {
		resp.Diagnostics.Append(updateName(ctx, &plan, r.Client())...)
	}
	if databasePasswordChanged(&plan, &state) {
		dbPass, diags := resolveDatabasePassword(ctx, req.Config, &plan)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		// The API can lose its connection to the project database while changing the password. Setting the same
		// password again leaves the same result, so sending it again is safe.
		err := retry.WhenErrMessageContains(ctx, databasePasswordRetryTimeout, func(ctx context.Context) error {
			return updateDatabasePassword(ctx, &plan, r.Client(), dbPass)
		}, connectionTerminatedMessage)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", err.Error())
		}
	}

	// optional attributes
	if !plan.InstanceSize.IsNull() && !plan.InstanceSize.Equal(state.InstanceSize) {
		resp.Diagnostics.Append(updateInstanceSize(ctx, &plan, r.Client(), updateTimeout)...)
	}
	if !plan.LegacyApiKeysEnabled.IsNull() && !plan.LegacyApiKeysEnabled.Equal(state.LegacyApiKeysEnabled) {
		resp.Diagnostics.Append(updateLegacyAPIKeysEnabled(ctx, &plan, r.Client())...)
	}

	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ProjectResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// A missing permission is always retried. With force_destroy, a project that isn't ready for deletion is retried
	// too, for as long as the delete timeout allows.
	timeout := permissionRetryTimeout
	retryMessages := []string{missingPermissionMessage}
	if data.ForceDestroy.ValueBool() {
		deleteTimeout, diags := r.DeleteTimeout(ctx, data.Timeouts)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}

		tflog.Trace(ctx, fmt.Sprintf("force_destroy: %s", data.Id.ValueString()))
		timeout = deleteTimeout
		retryMessages = append(retryMessages, projectNotReadyForDeletionMessage)
	}

	err := retry.WhenErrMessageContains(ctx, timeout, func(ctx context.Context) error {
		return deleteProject(ctx, &data, r.Client())
	}, retryMessages...)

	if errs.NotFound(err) {
		tflog.Trace(ctx, fmt.Sprintf("project not found: %s", data.Id.ValueString()))
		return
	}

	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	tflog.Trace(ctx, "delete project")
}

func (r *projectResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func createProject(ctx context.Context, data *ProjectResourceModel, client *api.ClientWithResponses, dbPass string) diag.Diagnostics {
	regionSelection := api.V1CreateProjectBodyRegionSelection0{
		Type: api.Specific,
		Code: api.V1CreateProjectBodyRegionSelection0Code(data.Region.ValueString()),
	}

	region := api.V1CreateProjectBody_RegionSelection{}
	if err := region.FromV1CreateProjectBodyRegionSelection0(regionSelection); err != nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic(
			"Internal Error",
			fmt.Sprintf("Failed to configure region selection: %s", err),
		)}
	}
	body := api.V1CreateAProjectJSONRequestBody{
		OrganizationSlug: data.OrganizationId.ValueString(),
		Name:             data.Name.ValueString(),
		DbPass:           dbPass,
		RegionSelection:  &region,
	}
	if !data.InstanceSize.IsUnknown() && !data.InstanceSize.IsNull() {
		body.DesiredInstanceSize = new(api.V1CreateProjectBodyDesiredInstanceSize(data.InstanceSize.ValueString()))
	}

	httpResp, err := client.V1CreateAProjectWithResponse(ctx, body)
	if err != nil {
		msg := fmt.Sprintf("Unable to create project, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if httpResp.JSON201 == nil {
		msg := fmt.Sprintf("Unable to create project, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	data.Id = types.StringValue(httpResp.JSON201.Id)

	return nil
}

// readProject refreshes data from the API. It returns an errs.NotFoundErr when the project no longer exists.
func readProject(ctx context.Context, data *ProjectResourceModel, client *api.ClientWithResponses) error {
	projectResp, err := client.V1GetProjectWithResponse(ctx, data.Id.ValueString())
	if err != nil {
		return fmt.Errorf("unable to read project, got error: %w", err)
	}

	if projectResp.StatusCode() == http.StatusNotFound {
		return errs.NewNotFoundErr("project", data.Id.ValueString())
	}

	if projectResp.JSON200 == nil {
		return fmt.Errorf("unable to read project, got status %d: %s", projectResp.StatusCode(), projectResp.Body)
	}

	project := projectResp.JSON200
	data.OrganizationId = types.StringValue(project.OrganizationId)
	data.Name = types.StringValue(project.Name)
	data.Region = types.StringValue(project.Region)
	// Nano is the base compute size and has no addon, so it is the default
	// when no compute_instance addon is selected.
	data.InstanceSize = types.StringValue(string(api.V1CreateProjectBodyDesiredInstanceSizeNano))

	legacyKeysResp, err := client.V1GetProjectLegacyApiKeysWithResponse(ctx, project.Id)
	if err != nil {
		return fmt.Errorf("unable to read project legacy api keys state, got error: %w", err)
	}

	if legacyKeysResp.JSON200 == nil {
		// This API endpoint will be removed in the future, so explicitly check for HTTP 404 Not Found.
		if legacyKeysResp.StatusCode() != http.StatusNotFound {
			return fmt.Errorf("unable to read project legacy api keys, got status %d: %s", legacyKeysResp.StatusCode(), legacyKeysResp.Body)
		}

		data.LegacyApiKeysEnabled = types.BoolValue(false)
	} else {
		data.LegacyApiKeysEnabled = types.BoolValue(legacyKeysResp.JSON200.Enabled)
	}

	addonsResp, err := client.V1ListProjectAddonsWithResponse(ctx, project.Id)
	if err != nil {
		return fmt.Errorf("unable to read project addons, got error: %w", err)
	}

	if addonsResp.JSON200 == nil {
		return fmt.Errorf("unable to read project addons, got status %d: %s", addonsResp.StatusCode(), addonsResp.Body)
	}

	for _, addon := range addonsResp.JSON200.SelectedAddons {
		if addon.Type != api.ListProjectAddonsResponseSelectedAddonsTypeComputeInstance {
			continue
		}

		val, err := addon.Variant.Id.AsListProjectAddonsResponseSelectedAddonsVariantId0()
		if err != nil {
			return fmt.Errorf("unable to read compute instance addon, got error: %w", err)
		}

		data.InstanceSize = types.StringValue(strings.TrimPrefix(string(val), "ci_"))
		break
	}

	return nil
}

// deleteProject deletes the project. It returns an errs.NotFoundErr when the project no longer exists.
func deleteProject(ctx context.Context, data *ProjectResourceModel, client *api.ClientWithResponses) error {
	httpResp, err := client.V1DeleteAProjectWithResponse(ctx, data.Id.ValueString())
	if err != nil {
		return fmt.Errorf("unable to delete project, got error: %w", err)
	}

	if httpResp.StatusCode() == http.StatusNotFound {
		return errs.NewNotFoundErr("project", data.Id.ValueString())
	}

	if httpResp.JSON200 == nil {
		if httpResp.StatusCode() == http.StatusBadRequest {
			return fmt.Errorf("unable to delete project: %w", &errs.BadRequestErr{
				Resource:   "project",
				ID:         data.Id.ValueString(),
				Message:    string(httpResp.Body),
				StatusCode: httpResp.StatusCode(),
			})
		}

		return fmt.Errorf("unable to delete project, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}

	return nil
}

func updateInstanceSize(ctx context.Context, plan *ProjectResourceModel, client *api.ClientWithResponses, timeout time.Duration) diag.Diagnostics {
	addon := api.ApplyProjectAddonBody_AddonVariant{}
	variant := api.ApplyProjectAddonBodyAddonVariant0("ci_" + plan.InstanceSize.ValueString())
	if err := addon.FromApplyProjectAddonBodyAddonVariant0(variant); err != nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic(
			"Internal Error",
			fmt.Sprintf("Failed to configure instance size: %s", err),
		)}
	}
	body := api.V1ApplyProjectAddonJSONRequestBody{
		AddonType:    api.ApplyProjectAddonBodyAddonTypeComputeInstance,
		AddonVariant: addon,
	}

	httpResp, err := client.V1ApplyProjectAddonWithResponse(ctx, plan.Id.ValueString(), body)
	if err != nil {
		msg := fmt.Sprintf("Unable to update project, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if httpResp.StatusCode() != http.StatusOK {
		msg := fmt.Sprintf("Unable to update project, got error: %s", string(httpResp.Body))
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	// Wait for project to be active after resize
	if diags := wait.ProjectActive(ctx, plan.Id.ValueString(), client, timeout); diags.HasError() {
		return diags
	}

	return nil
}

func updateLegacyAPIKeysEnabled(ctx context.Context, plan *ProjectResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	httpResp, err := client.V1UpdateProjectLegacyApiKeysWithResponse(ctx, plan.Id.ValueString(), &api.V1UpdateProjectLegacyApiKeysParams{
		Enabled: plan.LegacyApiKeysEnabled.ValueBool(),
	})
	if err != nil {
		msg := fmt.Sprintf("Unable to update legacy api keys, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.StatusCode() != http.StatusOK {
		msg := fmt.Sprintf("Unable to update legacy api keys, got error: %s", string(httpResp.Body))
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	return nil
}

func updateName(ctx context.Context, plan *ProjectResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	httpResp, err := client.V1UpdateAProjectWithResponse(ctx, plan.Id.ValueString(), api.V1UpdateProjectBody{
		Name: plan.Name.ValueString(),
	})
	if err != nil {
		msg := fmt.Sprintf("Unable to update project name, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if httpResp.StatusCode() != http.StatusOK {
		msg := fmt.Sprintf("Unable to update project name, got error: %s", string(httpResp.Body))
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	return nil
}

func updateDatabasePassword(ctx context.Context, plan *ProjectResourceModel, client *api.ClientWithResponses, dbPass string) error {
	httpResp, err := client.V1UpdateDatabasePasswordWithResponse(ctx, plan.Id.ValueString(), api.V1UpdatePasswordBody{
		Password: dbPass,
	})
	if err != nil {
		return fmt.Errorf("unable to update database password, got error: %w", err)
	}

	if httpResp.StatusCode() != http.StatusOK {
		return fmt.Errorf("unable to update database password, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}

	return nil
}

// databasePasswordChanged reports whether the project password must be pushed to
// the API. A write-only value is absent from state, so the _wo path is driven by
// its version counter instead of by comparing the secret itself.
func databasePasswordChanged(plan, state *ProjectResourceModel) bool {
	if !plan.DatabasePasswordWoVersion.IsNull() {
		return !plan.DatabasePasswordWoVersion.Equal(state.DatabasePasswordWoVersion)
	}
	return !plan.DatabasePassword.Equal(state.DatabasePassword)
}

// resolveDatabasePassword returns the password to send to the API. Write-only
// attributes are nulled out in plan and state by the framework, so the _wo value
// can only be read from config.
func resolveDatabasePassword(ctx context.Context, cfg tfsdk.Config, data *ProjectResourceModel) (string, diag.Diagnostics) {
	var wo types.String
	diags := cfg.GetAttribute(ctx, path.Root("database_password_wo"), &wo)
	if !wo.IsNull() {
		return wo.ValueString(), diags
	}
	return data.DatabasePassword.ValueString(), diags
}
