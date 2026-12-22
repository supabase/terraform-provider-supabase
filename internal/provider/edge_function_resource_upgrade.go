package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timetypes/timetypes"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// edgeFunctionResourceModelV0 is the version 0 state, in which created_at and updated_at were milliseconds since the
// Unix epoch. It describes state that is already saved, so don't change it along with EdgeFunctionResourceModel.
type edgeFunctionResourceModelV0 struct {
	ProjectRef  types.String `tfsdk:"project_ref"`
	Slug        types.String `tfsdk:"slug"`
	Name        types.String `tfsdk:"name"`
	Entrypoint  types.String `tfsdk:"entrypoint"`
	ImportMap   types.String `tfsdk:"import_map"`
	StaticFiles types.List   `tfsdk:"static_files"`
	VerifyJwt   types.Bool   `tfsdk:"verify_jwt"`

	Id            types.String `tfsdk:"id"`
	Version       types.Int64  `tfsdk:"version"`
	Status        types.String `tfsdk:"status"`
	Checksum      types.String `tfsdk:"checksum"`
	LocalChecksum types.String `tfsdk:"local_checksum"`
	CreatedAt     types.Int64  `tfsdk:"created_at"`
	UpdatedAt     types.Int64  `tfsdk:"updated_at"`
}

// edgeFunctionSchemaV0 returns the version 0 schema. It's only used to decode saved state, so it leaves out
// descriptions and plan modifiers.
func edgeFunctionSchemaV0() *schema.Schema {
	return &schema.Schema{
		Attributes: map[string]schema.Attribute{
			"project_ref":    schema.StringAttribute{Required: true},
			"slug":           schema.StringAttribute{Required: true},
			"name":           schema.StringAttribute{Optional: true, Computed: true},
			"entrypoint":     schema.StringAttribute{Required: true},
			"import_map":     schema.StringAttribute{Optional: true},
			"static_files":   schema.ListAttribute{Optional: true, ElementType: types.StringType},
			"verify_jwt":     schema.BoolAttribute{Optional: true, Computed: true},
			"id":             schema.StringAttribute{Computed: true},
			"version":        schema.Int64Attribute{Computed: true},
			"status":         schema.StringAttribute{Computed: true},
			"checksum":       schema.StringAttribute{Computed: true},
			"local_checksum": schema.StringAttribute{Computed: true},
			"created_at":     schema.Int64Attribute{Computed: true},
			"updated_at":     schema.Int64Attribute{Computed: true},
		},
	}
}

// UpgradeState returns an upgrader for each earlier schema version. Terraform runs only the one for the saved version,
// so every upgrader must produce state for the current version.
func (r *edgeFunctionResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: {
			PriorSchema:   edgeFunctionSchemaV0(),
			StateUpgrader: upgradeEdgeFunctionStateV0,
		},
	}
}

// upgradeEdgeFunctionStateV0 converts created_at and updated_at to RFC 3339 and copies every other attribute.
func upgradeEdgeFunctionStateV0(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
	var prior edgeFunctionResourceModelV0

	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	data := EdgeFunctionResourceModel{
		ProjectRef:    prior.ProjectRef,
		Slug:          prior.Slug,
		Name:          prior.Name,
		Entrypoint:    prior.Entrypoint,
		ImportMap:     prior.ImportMap,
		StaticFiles:   prior.StaticFiles,
		VerifyJwt:     prior.VerifyJwt,
		Id:            prior.Id,
		Version:       prior.Version,
		Status:        prior.Status,
		Checksum:      prior.Checksum,
		LocalChecksum: prior.LocalChecksum,
		CreatedAt:     timetypes.NewRFC3339Null(),
		UpdatedAt:     timetypes.NewRFC3339Null(),
	}
	// A null number reads as 0, which would become 1970-01-01.
	if !prior.CreatedAt.IsNull() {
		data.CreatedAt = millisToRFC3339(prior.CreatedAt.ValueInt64())
	}
	if !prior.UpdatedAt.IsNull() {
		data.UpdatedAt = millisToRFC3339(prior.UpdatedAt.ValueInt64())
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
