package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/supabase/terraform-provider-supabase/internal/framework"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ datasource.DataSource = &networkBansDataSource{}

func NewNetworkBansDataSource() datasource.DataSource {
	d := networkBansDataSource{}
	d.SetName("network_bans")
	return &d
}

// Defines the data source implementation.
type networkBansDataSource struct {
	framework.DataSourceWithConfigure
}

// Describes the data source data model.
type NetworkBansDataSourceModel struct {
	ProjectRef          types.String `tfsdk:"project_ref"`
	BannedIpv4Addresses types.Set    `tfsdk:"banned_ipv4_addresses"`
}

func (d *networkBansDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the IP addresses that Supabase currently blocks from connecting to a project's database. Supabase manages the list, so this data source is read-only. Only IPv4 addresses are reported.\n\n" +
			"This is different from [network restrictions](https://supabase.com/docs/guides/platform/network-restrictions), which are an allow list that you set.",

		Attributes: map[string]schema.Attribute{
			"project_ref": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the project, for example `abcdefghijklmnopqrst`. Find it in the dashboard under **Project Settings** > **General**, or use the `id` of a `supabase_project`.",
				Required:            true,
			},
			"banned_ipv4_addresses": schema.SetAttribute{
				MarkdownDescription: "Banned IPv4 addresses, for example `1.2.3.4`. The set is empty when no address is banned.",
				Computed:            true,
				ElementType:         types.StringType,
			},
		},
	}
}

func (d *networkBansDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data NetworkBansDataSourceModel

	// Read Terraform configuration data into the model
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	httpResp, err := d.Client().V1ListAllNetworkBansWithResponse(ctx, data.ProjectRef.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read network bans, got error: %s", err))
		return
	}

	// API uses POST and returns 201 despite being a read operation
	if httpResp.JSON201 == nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read network bans, got status %d: %s", httpResp.StatusCode(), httpResp.Body))
		return
	}

	addresses := httpResp.JSON201.BannedIpv4Addresses
	if addresses == nil {
		addresses = []string{}
	}

	bannedAddresses, diags := types.SetValueFrom(ctx, types.StringType, addresses)
	if diags.HasError() {
		resp.Diagnostics.Append(diags...)
		return
	}

	data.BannedIpv4Addresses = bannedAddresses

	tflog.Trace(ctx, "read network bans data source")

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
