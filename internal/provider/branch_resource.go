package provider

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/internal/errs"
	"github.com/supabase/terraform-provider-supabase/internal/framework"
	"github.com/supabase/terraform-provider-supabase/internal/retry"
	"github.com/supabase/terraform-provider-supabase/internal/validators"
	"github.com/supabase/terraform-provider-supabase/internal/wait"
)

// branchInsertFailedMessage is the API error text returned, with status 409, when a branch can't be created yet, as
// happens shortly after the parent project is created or branching is enabled on it. No branch is created, so the
// request is safe to send again.
const branchInsertFailedMessage = "failed to insert preview branch"

// importedBranchKey marks an imported branch in private state.
const importedBranchKey = "imported"

// branchSecretDeprecationMessage returns the message shown when the database secret attribute name is used. The
// secrets are stored in state in plaintext, and the supabase_branch ephemeral resource reads them without storing them.
func branchSecretDeprecationMessage(name string) string {
	return "database." + name + " is deprecated and will be removed in a future major version. " +
		"It is stored in Terraform state in plaintext. " +
		"Read it with the supabase_branch ephemeral resource instead, which doesn't store it in state."
}

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                = &branchResource{}
	_ resource.ResourceWithImportState = &branchResource{}
)

func NewBranchResource() resource.Resource {
	r := branchResource{}
	r.SetName("branch")
	r.SetDefaultCreateTimeout(time.Minute*10, "How long to wait for the branch database to become healthy.")
	return &r
}

// branchResource defines the resource implementation.
type branchResource struct {
	framework.ResourceWithConfigure
	framework.WithTimeouts
}

type BranchDatabaseModel struct {
	Host      types.String `tfsdk:"host"`
	Password  types.String `tfsdk:"password"`
	Port      types.Int64  `tfsdk:"port"`
	User      types.String `tfsdk:"user"`
	JwtSecret types.String `tfsdk:"jwt_secret"`
	Version   types.String `tfsdk:"version"`
	Status    types.String `tfsdk:"status"`
	Id        types.String `tfsdk:"id"`
}

func (m BranchDatabaseModel) AttributeTypes() map[string]attr.Type {
	return map[string]attr.Type{
		"host":       types.StringType,
		"password":   types.StringType,
		"port":       types.Int64Type,
		"user":       types.StringType,
		"jwt_secret": types.StringType,
		"version":    types.StringType,
		"status":     types.StringType,
		"id":         types.StringType,
	}
}

// BranchResourceModel describes the resource data model.
type BranchResourceModel struct {
	GitBranch        types.String   `tfsdk:"git_branch"`
	ParentProjectRef types.String   `tfsdk:"parent_project_ref"`
	Region           types.String   `tfsdk:"region"`
	Persistent       types.Bool     `tfsdk:"persistent"`
	Database         types.Object   `tfsdk:"database"`
	Id               types.String   `tfsdk:"id"`
	Timeouts         timeouts.Value `tfsdk:"timeouts"`
}

func (r *branchResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "Creates and manages a database branch of a Supabase project: a separate project with its own database, " +
			"for development, testing or previews. See [Branching](https://supabase.com/docs/guides/deployment/branching).\n\n" +
			"-> **Plan requirements:** Branching is available on the Pro plan and above. On a Free plan, creating a branch fails. See [Supabase pricing](https://supabase.com/pricing) for details.\n\n" +
			"Creating a branch waits until its database is healthy. Set `timeouts.create` to change how long to wait. " +
			"The first branch you create for a project also turns branching on for it, which creates the project's default `Production` branch. " +
			"Destroying a branch deletes its database.\n\n" +
			"~> **Note:** `database.password` and `database.jwt_secret` are stored in Terraform state in plaintext. " +
			"They are deprecated and will be removed in a future major version. " +
			"Read them with the `supabase_branch` ephemeral resource instead, which doesn't store them in state. " +
			"See [Sensitive data in state](https://developer.hashicorp.com/terraform/language/state/sensitive-data).",

		Blocks: map[string]schema.Block{
			"timeouts": r.TimeoutsBlock(ctx),
		},

		Attributes: map[string]schema.Attribute{
			"git_branch": schema.StringAttribute{
				MarkdownDescription: "Name of the Git branch the database branch is for, for example `develop`. " +
					"It's also the branch's name in the dashboard. Changing it renames the branch in place.",
				Required: true,
			},
			"parent_project_ref": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the project to branch from, for example `abcdefghijklmnopqrst`. " +
					"Find it in the dashboard under **Project Settings** > **General**, or use the `id` of a `supabase_project`. " +
					"Changing it replaces the branch: Terraform deletes the existing branch, including its database, and creates a new one.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"region": schema.StringAttribute{
				MarkdownDescription: "Region where the branch database runs, for example `us-east-1`. " +
					"See [Regions](https://supabase.com/docs/guides/platform/regions) for the regions Supabase offers. " +
					"A code that isn't on that list, such as `us-east1`, fails at plan time. " +
					"If you leave it out, Supabase chooses the region. " +
					"Changing it replaces the branch: Terraform deletes the existing branch, including its database, and creates a new one. " +
					"Supabase doesn't report a branch's region, so after an import the region you configure is recorded without replacing the branch.",
				Optional: true,
				Validators: []validator.String{
					validators.Region(),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplaceIf(regionRequiresReplace, regionReplaceDescription, regionReplaceDescription),
				},
			},
			"persistent": schema.BoolAttribute{
				MarkdownDescription: "Whether the branch is persistent. A persistent branch stays until you delete it, " +
					"instead of being cleaned up with its Git branch, which suits long-lived environments such as staging. " +
					"Defaults to `false`. Setting it to `true` fails on plans that don't include persistent branches.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"database": schema.SingleNestedAttribute{
				MarkdownDescription: "Connection details of the branch database, filled in by Supabase.",
				Computed:            true,
				PlanModifiers: []planmodifier.Object{
					objectplanmodifier.UseStateForUnknown(),
				},
				Attributes: map[string]schema.Attribute{
					"host": schema.StringAttribute{
						MarkdownDescription: "Hostname of the branch database.",
						Computed:            true,
					},
					"port": schema.Int64Attribute{
						MarkdownDescription: "Port of the branch database.",
						Computed:            true,
					},
					"user": schema.StringAttribute{
						MarkdownDescription: "Database user to connect as.",
						Computed:            true,
					},
					"password": schema.StringAttribute{
						MarkdownDescription: "Password of the database user. " +
							"It is stored in state in plaintext and will be removed in a future major version. " +
							"Read it with the `supabase_branch` ephemeral resource instead.",
						DeprecationMessage: branchSecretDeprecationMessage("password"),
						Sensitive:          true,
						Computed:           true,
					},
					"jwt_secret": schema.StringAttribute{
						MarkdownDescription: "Secret the branch uses to sign and verify JSON Web Tokens (JWTs). " +
							"It is stored in state in plaintext and will be removed in a future major version. " +
							"Read it with the `supabase_branch` ephemeral resource instead.",
						DeprecationMessage: branchSecretDeprecationMessage("jwt_secret"),
						Sensitive:          true,
						Computed:           true,
					},
					"version": schema.StringAttribute{
						MarkdownDescription: "Postgres version of the branch database.",
						Computed:            true,
					},
					"status": schema.StringAttribute{
						MarkdownDescription: "Current status of the branch database, for example `ACTIVE_HEALTHY`. It is updated on every refresh.",
						Computed:            true,
					},
					"id": schema.StringAttribute{
						MarkdownDescription: "Reference ID of the branch's own project. A branch is a separate project, so pass this as `project_ref` to resources and data sources that should target the branch. It is not the same as `id`.",
						Computed:            true,
					},
				},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "UUID of the branch, not its project reference (use `database.id` for that). It's the second part of the import ID.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *branchResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data BranchResourceModel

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

	// Creating the branch, retrying the create and waiting for the branch share one deadline.
	deadline := time.Now().Add(createTimeout)
	resp.Diagnostics.Append(createBranch(ctx, &data, r.Client(), deadline)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Set the id first so Terraform taints the branch if waiting for it fails. Set parent_project_ref and region with
	// it: a refresh can't recover them, and without them an untainted branch is replaced.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), data.Id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("parent_project_ref"), data.ParentProjectRef)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("region"), data.Region)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The API returns the branch before its database is provisioned, so wait for it and keep the details of the
	// healthy branch.
	branch, diags := wait.BranchActive(ctx, data.Id.ValueString(), r.Client(), time.Until(deadline))
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := setBranchDatabase(ctx, &data, branch); err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	tflog.Trace(ctx, "created a resource")

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *branchResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data BranchResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := readBranch(ctx, &data, r.Client())
	if errs.NotFound(err) {
		tflog.Info(ctx, "branch not found. Removing from state.")
		resp.State.RemoveResource(ctx)
		return
	}

	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *branchResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data BranchResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(updateBranch(ctx, &data, r.Client())...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *branchResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data BranchResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := deleteBranch(ctx, &data, r.Client())
	if errs.NotFound(err) {
		return
	}

	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
	}
}

func (r *branchResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectRef, id, diags := parseProjectScopedImportID(req.ID, "branch_id")
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("parent_project_ref"), projectRef)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, importedBranchKey, []byte("true"))...)
}

const regionReplaceDescription = "Changing the region replaces the branch, except when an imported branch has no region recorded yet."

// No API call returns a branch's region, so an imported branch has none to compare with. Replacing it on that guess
// would delete its database.
func regionRequiresReplace(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	imported, diags := req.Private.GetKey(ctx, importedBranchKey)
	resp.Diagnostics.Append(diags...)
	resp.RequiresReplace = !req.StateValue.IsNull() || imported == nil
}

func updateBranch(ctx context.Context, plan *BranchResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	httpResp, err := client.V1UpdateABranchConfigWithResponse(ctx, plan.Id.ValueString(), api.UpdateBranchBody{
		BranchName: plan.GitBranch.ValueStringPointer(),
		GitBranch:  plan.GitBranch.ValueStringPointer(),
		Persistent: plan.Persistent.ValueBoolPointer(),
	})
	if err != nil {
		msg := fmt.Sprintf("Unable to update branch, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to update branch, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	return nil
}

// readBranch refreshes state from the API. It returns an errs.NotFoundErr when the branch no longer exists.
func readBranch(ctx context.Context, state *BranchResourceModel, client *api.ClientWithResponses) error {
	if err := readBranchDatabase(ctx, state, client); err != nil {
		return err
	}
	return readBranchFromList(ctx, state, client)
}

// readBranchFromList refreshes git_branch and persistent from the parent project's branch list, the only response
// that includes them.
func readBranchFromList(ctx context.Context, state *BranchResourceModel, client *api.ClientWithResponses) error {
	if state.ParentProjectRef.IsNull() || state.Id.IsNull() {
		return nil
	}
	httpResp, err := client.V1ListAllBranchesWithResponse(ctx, state.ParentProjectRef.ValueString())
	if err != nil {
		return fmt.Errorf("unable to read branch, got error: %w", err)
	}
	if httpResp.JSON200 == nil {
		return fmt.Errorf("unable to read branch, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}
	for _, branch := range *httpResp.JSON200 {
		if branch.Id.String() == state.Id.ValueString() {
			state.GitBranch = types.StringPointerValue(branch.GitBranch)
			state.Persistent = types.BoolValue(branch.Persistent)
			return nil
		}
	}
	return nil
}

// readBranchDatabase refreshes the database block from the API. It returns an errs.NotFoundErr when the branch no longer exists.
func readBranchDatabase(ctx context.Context, state *BranchResourceModel, client *api.ClientWithResponses) error {
	branch, err := getBranchDetail(ctx, state.Id.ValueString(), client)
	if err != nil {
		return err
	}
	return setBranchDatabase(ctx, state, branch)
}

// getBranchDetail returns the database details of the branch with UUID id. It returns an errs.NotFoundErr when the
// branch doesn't exist.
func getBranchDetail(ctx context.Context, id string, client *api.ClientWithResponses) (*api.BranchDetailResponse, error) {
	httpResp, err := client.V1GetABranchConfigWithResponse(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("unable to read branch database, got error: %w", err)
	}
	if httpResp.StatusCode() == http.StatusNotFound {
		return nil, errs.NewNotFoundErr("branch", id)
	}
	if httpResp.StatusCode() == http.StatusOK && httpResp.JSON200 == nil {
		// The client decodes a 200 only when it's labeled as JSON. The body holds the branch's password and JWT
		// secret, so leave it out of the error.
		return nil, fmt.Errorf("unable to read branch database, got status 200 with content type %q",
			httpResp.HTTPResponse.Header.Get("Content-Type"))
	}
	if httpResp.JSON200 == nil {
		return nil, fmt.Errorf("unable to read branch database, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}
	return httpResp.JSON200, nil
}

// setBranchDatabase sets the database block of state from the branch details.
func setBranchDatabase(ctx context.Context, state *BranchResourceModel, branch *api.BranchDetailResponse) error {
	database := BranchDatabaseModel{
		Id:        types.StringValue(branch.Ref),
		Host:      types.StringValue(branch.DbHost),
		Port:      types.Int64Value(int64(branch.DbPort)),
		User:      types.StringPointerValue(branch.DbUser),
		Password:  types.StringPointerValue(branch.DbPass),
		JwtSecret: types.StringPointerValue(branch.JwtSecret),
		Version:   types.StringValue(branch.PostgresVersion),
		Status:    types.StringValue(string(branch.Status)),
	}
	db, diags := types.ObjectValueFrom(ctx, database.AttributeTypes(), database)
	state.Database = db
	if diags.HasError() {
		return fmt.Errorf("unable to read branch database, got error: %v", diags)
	}
	return nil
}

// createBranch enables branching on the parent project if needed, then creates the branch. It retries the branch
// create until deadline while the API reports branchInsertFailedMessage.
func createBranch(ctx context.Context, plan *BranchResourceModel, client *api.ClientWithResponses, deadline time.Time) diag.Diagnostics {
	resp, err := client.V1ListAllBranchesWithResponse(ctx, plan.ParentProjectRef.ValueString())
	if err != nil {
		msg := fmt.Sprintf("Unable to enable branching, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	// 1. Enable branching
	if resp.StatusCode() == http.StatusOK && resp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to list branches, got status %d: %s", resp.StatusCode(), resp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if resp.StatusCode() == http.StatusUnprocessableEntity ||
		(resp.StatusCode() == http.StatusOK && len(*resp.JSON200) == 0) {
		httpResp, err := client.V1CreateABranchWithResponse(ctx, plan.ParentProjectRef.ValueString(), api.CreateBranchBody{
			BranchName: "Production",
			IsDefault:  new(true),
		})
		if err != nil {
			msg := fmt.Sprintf("Unable to enable branching, got error: %s", err)
			return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
		}
		if httpResp.JSON201 == nil {
			msg := fmt.Sprintf("Unable to enable branching, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
			return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
		}
	}
	// 2. Create branch database
	// With no time left the retry sends nothing and fails with a bare context error, so name the operation instead.
	if time.Until(deadline) <= 0 {
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error",
			"unable to create branch, timeouts.create ran out before the create request could be sent")}
	}
	err = retry.WhenErrMessageContains(ctx, time.Until(deadline), func(ctx context.Context) error {
		return createBranchDatabase(ctx, plan, client)
	}, branchInsertFailedMessage)

	if err != nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", err.Error())}
	}
	return nil
}

// createBranchDatabase creates the branch and sets its computed fields in plan.
func createBranchDatabase(ctx context.Context, plan *BranchResourceModel, client *api.ClientWithResponses) error {
	httpResp, err := client.V1CreateABranchWithResponse(ctx, plan.ParentProjectRef.ValueString(), api.CreateBranchBody{
		BranchName: plan.GitBranch.ValueString(),
		GitBranch:  plan.GitBranch.ValueStringPointer(),
		Region:     plan.Region.ValueStringPointer(),
		Persistent: plan.Persistent.ValueBoolPointer(),
	})
	if err != nil {
		return fmt.Errorf("unable to create branch, got error: %w", err)
	}
	if httpResp.JSON201 == nil {
		return fmt.Errorf("unable to create branch, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}
	plan.Id = types.StringValue(httpResp.JSON201.Id.String())
	plan.Persistent = types.BoolValue(httpResp.JSON201.Persistent)
	return nil
}

func deleteBranch(ctx context.Context, state *BranchResourceModel, client *api.ClientWithResponses) error {
	httpResp, err := client.V1DeleteABranchWithResponse(ctx, state.Id.ValueString(), &api.V1DeleteABranchParams{})
	if err != nil {
		return fmt.Errorf("unable to delete branch, got error: %w", err)
	}

	if httpResp.StatusCode() == http.StatusNotFound {
		return errs.NewNotFoundErr("branch", state.Id.ValueString())
	}

	// on 422 --> attempt demote and retry
	if httpResp.StatusCode() == http.StatusUnprocessableEntity {
		if err := demoteBranch(ctx, state, client); err != nil {
			return err
		}

		httpResp, err = client.V1DeleteABranchWithResponse(ctx, state.Id.ValueString(), &api.V1DeleteABranchParams{})
		if err != nil {
			return fmt.Errorf("unable to delete branch, got error: %w", err)
		}
	}

	if httpResp.StatusCode() != http.StatusOK {
		return fmt.Errorf("unable to delete branch, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}
	return nil
}

func demoteBranch(ctx context.Context, state *BranchResourceModel, client *api.ClientWithResponses) error {
	httpResp, err := client.V1UpdateABranchConfigWithResponse(ctx, state.Id.ValueString(), api.UpdateBranchBody{
		Persistent: new(false),
	})
	if err != nil {
		return fmt.Errorf("unable to demote persistent branch, got error: %w", err)
	}

	if httpResp.JSON200 == nil {
		return fmt.Errorf("unable to demote persistent branch, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}
	return nil
}
