package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/supabase/terraform-provider-supabase/internal/framework"
)

var _ ephemeral.EphemeralResource = &branchEphemeralResource{}

func NewBranchEphemeralResource() ephemeral.EphemeralResource {
	r := branchEphemeralResource{}
	r.SetName("branch")
	return &r
}

// branchEphemeralResource reads the database connection details of a branch without storing them in state.
type branchEphemeralResource struct {
	framework.EphemeralResourceWithConfigure
}

// BranchEphemeralResourceModel describes the ephemeral resource data model.
type BranchEphemeralResourceModel struct {
	Id         types.String `tfsdk:"id"`
	ProjectRef types.String `tfsdk:"project_ref"`
	Host       types.String `tfsdk:"host"`
	Port       types.Int64  `tfsdk:"port"`
	User       types.String `tfsdk:"user"`
	Password   types.String `tfsdk:"password"`
	JwtSecret  types.String `tfsdk:"jwt_secret"`
	Version    types.String `tfsdk:"version"`
	Status     types.String `tfsdk:"status"`
}

func (r *branchEphemeralResource) Schema(ctx context.Context, req ephemeral.SchemaRequest, resp *ephemeral.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the database connection details of a branch, including its password and JWT secret, " +
			"without storing them in Terraform state or plan files. " +
			"Use it instead of the `database` attribute of `supabase_branch` to pass these secrets to write-only attributes, " +
			"provider configurations or other ephemeral contexts.\n\n" +
			"-> **Terraform version:** Ephemeral resources require Terraform 1.10 or later. " +
			"See [Ephemeral resources](https://developer.hashicorp.com/terraform/language/resources/ephemeral).",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "UUID of the branch to read, not its project reference. Use the `id` of a `supabase_branch`.",
				Required:            true,
			},
			"project_ref": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the branch's own project. A branch is a separate project, so pass this as `project_ref` to resources and data sources that should target the branch.",
				Computed:            true,
			},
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
				MarkdownDescription: "Password of the database user.",
				Sensitive:           true,
				Computed:            true,
			},
			"jwt_secret": schema.StringAttribute{
				MarkdownDescription: "Secret the branch uses to sign and verify JSON Web Tokens (JWTs).",
				Sensitive:           true,
				Computed:            true,
			},
			"version": schema.StringAttribute{
				MarkdownDescription: "Postgres version of the branch database.",
				Computed:            true,
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "Status of the branch database when it was read, for example `ACTIVE_HEALTHY`.",
				Computed:            true,
			},
		},
	}
}

func (r *branchEphemeralResource) Open(ctx context.Context, req ephemeral.OpenRequest, resp *ephemeral.OpenResponse) {
	var data BranchEphemeralResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	branch, err := getBranchDetail(ctx, data.Id.ValueString(), r.Client())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	data.ProjectRef = types.StringValue(branch.Ref)
	data.Host = types.StringValue(branch.DbHost)
	data.Port = types.Int64Value(int64(branch.DbPort))
	data.User = types.StringPointerValue(branch.DbUser)
	data.Password = types.StringPointerValue(branch.DbPass)
	data.JwtSecret = types.StringPointerValue(branch.JwtSecret)
	data.Version = types.StringValue(branch.PostgresVersion)
	data.Status = types.StringValue(string(branch.Status))

	resp.Diagnostics.Append(resp.Result.Set(ctx, &data)...)
}
