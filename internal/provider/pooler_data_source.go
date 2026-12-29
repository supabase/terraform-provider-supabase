package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/supabase/terraform-provider-supabase/internal/framework"
	"github.com/supabase/terraform-provider-supabase/internal/gen/api"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ datasource.DataSource = &poolerDataSource{}

func NewPoolerDataSource() datasource.DataSource {
	d := poolerDataSource{}
	d.SetName("pooler")
	return &d
}

// poolerDataSource defines the data source implementation.
type poolerDataSource struct {
	framework.DataSourceWithConfigure
}

// PoolerDataSourceModel describes the data source data model.
type PoolerDataSourceModel struct {
	ProjectRef types.String  `tfsdk:"project_ref"`
	Url        types.MapType `tfsdk:"url"`
}

func (d *poolerDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "Reads the connection strings of a project's [connection pooler](https://supabase.com/docs/guides/database/connecting-to-postgres#connection-pooler), which sits in front of the project's primary database. It works with a project or a branch: pass the branch's own `project_ref`.\n\n" +
			"Only the primary database is included. Poolers of read replicas aren't returned.",

		Attributes: map[string]schema.Attribute{
			"project_ref": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the project or branch to look up, for example `abcdefghijklmnopqrst`. Find it in the dashboard under **Project Settings** > **General**, or use the `id` of a `supabase_project` (or the `database.id` of a `supabase_branch`).",
				Required:            true,
			},
			"url": schema.MapAttribute{
				MarkdownDescription: "Map of pooler mode to connection string. The keys are `transaction` and `session`. A project can have only some modes, so a key can be missing: use `lookup(data.supabase_pooler.x.url, \"transaction\", null)` to read one safely. The strings contain the placeholder `[YOUR-PASSWORD]` instead of the database password. Replace it with the password you set for the project.",
				Computed:            true,
				ElementType:         types.StringType,
			},
		},
	}
}

func (d *poolerDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var projectRef types.String

	// Read Terraform configuration data into the model
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("project_ref"), &projectRef)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// If applicable, this is a great opportunity to initialize any necessary
	// provider client data and make a call using it.
	httpResp, err := d.Client().V1GetPoolerConfigWithResponse(ctx, projectRef.ValueString())
	if err != nil {
		msg := fmt.Sprintf("Unable to read pooler, got error: %s", err)
		resp.Diagnostics.AddError("Client Error", msg)
		return
	}
	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read pooler, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		resp.Diagnostics.AddError("Client Error", msg)
		return
	}

	url := map[string]string{}
	for _, pooler := range *httpResp.JSON200 {
		if pooler.DatabaseType == api.SupavisorConfigResponseOutputDatabaseTypePRIMARY {
			url[string(pooler.PoolMode)] = pooler.ConnectionString
		}
	}

	// Write logs using the tflog package
	// Documentation: https://terraform.io/plugin/log
	tflog.Trace(ctx, "read a data source")

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("url"), url)...)
}
