package provider

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/supabase/terraform-provider-supabase/internal/framework"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ datasource.DataSource = &branchDataSource{}

func NewBranchDataSource() datasource.DataSource {
	d := branchDataSource{}
	d.SetName("branch")
	return &d
}

// branchDataSource defines the data source implementation.
type branchDataSource struct {
	framework.DataSourceWithConfigure
}

// BranchDataSourceModel describes the data source data model.
type BranchDataSourceModel struct {
	ProjectRef types.String `tfsdk:"project_ref"`
	GitBranch  types.String `tfsdk:"git_branch"`
	Id         types.String `tfsdk:"id"`
}

func (d *branchDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "Lists the database branches of a project, not including its default (production) branch. " +
			"The set is empty when the project has no other branches.\n\n" +
			"~> **Upcoming change:** This data source returns every branch of a project, so in a future release it will be available as `supabase_branches`, " +
			"and `supabase_branch` will return a single branch.\n\n" +
			"-> **Plan requirements:** Branching is available on the Pro plan and above. See [Supabase pricing](https://supabase.com/pricing) for details.",

		Attributes: map[string]schema.Attribute{
			"parent_project_ref": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the project to list the branches of, for example `abcdefghijklmnopqrst`. " +
					"Find it in the dashboard under **Project Settings** > **General**, or use the `id` of a `supabase_project`.",
				Required: true,
			},
			"branches": schema.SetNestedAttribute{
				MarkdownDescription: "The project's branches, other than its default branch, as an unordered set.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"project_ref": schema.StringAttribute{
							MarkdownDescription: "Reference ID of the branch's own project. Pass it as `project_ref` to resources and data sources that should target the branch.",
							Computed:            true,
						},
						"git_branch": schema.StringAttribute{
							MarkdownDescription: "Name of the Git branch the database branch is for. Null if the branch isn't linked to a Git branch.",
							Computed:            true,
						},
						"id": schema.StringAttribute{
							MarkdownDescription: "UUID of the branch.",
							Computed:            true,
						},
					},
				},
			},
		},
	}
}

func (d *branchDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var projectRef types.String

	// Read Terraform configuration data into the model
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("parent_project_ref"), &projectRef)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// If applicable, this is a great opportunity to initialize any necessary
	// provider client data and make a call using it.
	httpResp, err := d.Client().V1ListAllBranchesWithResponse(ctx, projectRef.ValueString())
	if err != nil {
		msg := fmt.Sprintf("Unable to read branch, got error: %s", err)
		resp.Diagnostics.AddError("Client Error", msg)
		return
	}
	// Create an empty array if branching is disabled
	if httpResp.StatusCode() == http.StatusUnprocessableEntity {
		httpResp.JSON200 = &[]api.BranchResponseOutput{}
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read branch, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		resp.Diagnostics.AddError("Client Error", msg)
		return
	}

	branches := make([]BranchDataSourceModel, 0)
	for _, branch := range *httpResp.JSON200 {
		if branch.IsDefault {
			continue
		}
		branches = append(branches, BranchDataSourceModel{
			Id:         types.StringValue(branch.Id.String()),
			GitBranch:  types.StringPointerValue(branch.GitBranch),
			ProjectRef: types.StringValue(branch.ProjectRef),
		})
	}

	// Write logs using the tflog package
	// Documentation: https://terraform.io/plugin/log
	tflog.Trace(ctx, "read a data source")

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("branches"), &branches)...)
}
