package provider

import (
	"context"
	"fmt"
	"net/http"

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
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/supabase/cli/pkg/api"
	"github.com/supabase/terraform-provider-supabase/internal/errs"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                = &BranchResource{}
	_ resource.ResourceWithImportState = &BranchResource{}
)

func NewBranchResource() resource.Resource {
	return &BranchResource{}
}

// BranchResource defines the resource implementation.
type BranchResource struct {
	client *api.ClientWithResponses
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

func (r *BranchResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_branch"
}

func (r *BranchResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "Branch database resource.\n\n" +
			"-> **Plan requirements:** Branching is available on the Pro plan and above. See [Supabase pricing](https://supabase.com/pricing) for details.\n\n" +
			"Creating a branch waits until its database is healthy, which usually takes a few minutes. Set `timeouts.create` to change how long to wait (default `5m`).",

		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{
				Create:            true,
				CreateDescription: "Defaults to 5m",
			}),
		},

		Attributes: map[string]schema.Attribute{
			"git_branch": schema.StringAttribute{
				MarkdownDescription: "Git branch",
				Required:            true,
			},
			"parent_project_ref": schema.StringAttribute{
				MarkdownDescription: "Parent project ref. Changing this forces a new resource to be created.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"region": schema.StringAttribute{
				MarkdownDescription: "Database region",
				Optional:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"persistent": schema.BoolAttribute{
				MarkdownDescription: "Branch persistency",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"database": schema.SingleNestedAttribute{
				MarkdownDescription: "Database connection details",
				Computed:            true,
				PlanModifiers: []planmodifier.Object{
					objectplanmodifier.UseStateForUnknown(),
				},
				Attributes: map[string]schema.Attribute{
					"host": schema.StringAttribute{
						MarkdownDescription: "Host",
						Computed:            true,
					},
					"port": schema.Int64Attribute{
						MarkdownDescription: "Port",
						Computed:            true,
					},
					"user": schema.StringAttribute{
						MarkdownDescription: "User",
						Computed:            true,
					},
					"password": schema.StringAttribute{
						MarkdownDescription: "Password",
						Sensitive:           true,
						Computed:            true,
					},
					"jwt_secret": schema.StringAttribute{
						MarkdownDescription: "JWT secret",
						Sensitive:           true,
						Computed:            true,
					},
					"version": schema.StringAttribute{
						MarkdownDescription: "Postgres version",
						Computed:            true,
					},
					"status": schema.StringAttribute{
						MarkdownDescription: "Status",
						Computed:            true,
					},
					"id": schema.StringAttribute{
						MarkdownDescription: "Branch project ref",
						Computed:            true,
					},
				},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Branch identifier",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *BranchResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if client, ok := extractClient(req.ProviderData, &resp.Diagnostics); ok {
		r.client = client
	}
}

func (r *BranchResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data BranchResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	createTimeout, diags := data.Timeouts.Create(ctx, defaultWaitTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(createBranch(ctx, &data, r.client)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Set the id first so Terraform taints the branch if waiting for it fails.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), data.Id)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The API returns the branch before its database is provisioned, so wait for it and keep the details of the
	// healthy branch.
	branch, diags := waitForBranchActive(ctx, data.Id.ValueString(), r.client, createTimeout)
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

func (r *BranchResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data BranchResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := readBranch(ctx, &data, r.client)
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

func (r *BranchResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data BranchResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(updateBranch(ctx, &data, r.client)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *BranchResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data BranchResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := deleteBranch(ctx, &data, r.client)
	if errs.NotFound(err) {
		return
	}

	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
	}
}

func (r *BranchResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectRef, id, diags := parseProjectScopedImportID(req.ID, "branch_id")
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("parent_project_ref"), projectRef)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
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

	plan.ParentProjectRef = types.StringValue(httpResp.JSON200.ParentProjectRef)
	plan.GitBranch = types.StringPointerValue(httpResp.JSON200.GitBranch)
	plan.Persistent = types.BoolValue(httpResp.JSON200.Persistent)
	if err := readBranchDatabase(ctx, plan, client); err != nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", err.Error())}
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
	httpResp, err := client.V1GetABranchConfigWithResponse(ctx, state.Id.ValueString())
	if err != nil {
		return fmt.Errorf("unable to read branch database, got error: %w", err)
	}
	if httpResp.StatusCode() == http.StatusNotFound {
		return errs.NewNotFoundErr("branch", state.Id.ValueString())
	}
	if httpResp.JSON200 == nil {
		return fmt.Errorf("unable to read branch database, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}
	return setBranchDatabase(ctx, state, httpResp.JSON200)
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

func createBranch(ctx context.Context, plan *BranchResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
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
	httpResp, err := client.V1CreateABranchWithResponse(ctx, plan.ParentProjectRef.ValueString(), api.CreateBranchBody{
		BranchName: plan.GitBranch.ValueString(),
		GitBranch:  plan.GitBranch.ValueStringPointer(),
		Region:     plan.Region.ValueStringPointer(),
		Persistent: plan.Persistent.ValueBoolPointer(),
	})
	if err != nil {
		msg := fmt.Sprintf("Unable to create branch, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if httpResp.JSON201 == nil {
		msg := fmt.Sprintf("Unable to create branch, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	// Update computed fields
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
