package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/internal/errs"
	"github.com/supabase/terraform-provider-supabase/internal/framework"
)

var (
	_ resource.Resource                = &migrationResource{}
	_ resource.ResourceWithModifyPlan  = &migrationResource{}
	_ resource.ResourceWithImportState = &migrationResource{}
)

// migrationVersionPattern matches a migration version, which the Management API defines as digits only.
var migrationVersionPattern = regexp.MustCompile(`^[0-9]+$`)

func NewMigrationResource() resource.Resource {
	r := migrationResource{}
	r.SetName("migration")
	return &r
}

type migrationResource struct {
	framework.ResourceWithConfigure
}

type MigrationResourceModel struct {
	ProjectRef types.String `tfsdk:"project_ref"`
	Name       types.String `tfsdk:"name"`
	Query      types.String `tfsdk:"query"`
	Rollback   types.String `tfsdk:"rollback"`
	Version    types.String `tfsdk:"version"`
}

func (r *migrationResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Applies a SQL migration to a Supabase project's database through the Management API, and records it in the same migration history that the Supabase CLI uses. " +
			"The provider never connects to the database directly, so no database password is needed. " +
			"A migration is append-only: once applied, changing `query` is rejected at plan time, and the fix is to add a new `supabase_migration` resource. " +
			"Destroying this resource only removes it from Terraform state. The migration stays applied and stays in the migration history, because the API can only roll back a migration together with every later one, which could undo migrations that Terraform doesn't manage.",
		Attributes: map[string]schema.Attribute{
			"project_ref": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the project, for example `abcdefghijklmnopqrst`. " +
					"Find it in the dashboard under **Project Settings** > **General**, or use the `id` of a `supabase_project`. Changing it replaces the migration, which applies the SQL to the new project.",
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the migration, as shown in the migration history. Changing it updates the history entry without running any SQL.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"query": schema.StringAttribute{
				MarkdownDescription: "SQL to apply, for example read from a file with `file()`. An applied migration is immutable, so changing `query` after it was applied is a plan-time error. Add a new `supabase_migration` resource instead.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			"rollback": schema.StringAttribute{
				MarkdownDescription: "SQL that undoes the migration, stored with the history entry for tools that roll migrations back. Terraform never runs it. Changing it updates the history entry without running any SQL.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"version": schema.StringAttribute{
				MarkdownDescription: "Version that Supabase assigned to the migration, a UTC timestamp such as `20250312000000`. It identifies the entry in the migration history.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

// ModifyPlan rejects a change to query on a migration that is already applied.
//
// RequiresReplace is not used on purpose: replacing the resource would apply the new SQL without undoing the old
// SQL, which could drop data or fail on objects that already exist.
func (r *migrationResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// A create has no prior state, and a destroy has no planned state.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	var state, plan MigrationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Query.IsUnknown() || state.Query.IsNull() || state.Query.IsUnknown() {
		return
	}
	// A project_ref change replaces the resource, which applies the query to another project.
	if !plan.ProjectRef.IsUnknown() && !plan.ProjectRef.Equal(state.ProjectRef) {
		return
	}

	if !plan.Query.Equal(state.Query) {
		resp.Diagnostics.AddAttributeError(
			path.Root("query"),
			"Migration Query Cannot Be Changed",
			"This migration has already been applied, and applied migrations are immutable. Changing query would apply the new SQL without undoing the old SQL. "+
				"Revert query to the applied value, or add a new supabase_migration resource with the new SQL.",
		)
	}
}

func (r *migrationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data MigrationResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := createMigration(ctx, &data, r.Client()); err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	tflog.Trace(ctx, "applied migration")

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *migrationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data MigrationResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := readMigration(ctx, &data, r.Client())
	if errs.NotFound(err) {
		tflog.Info(ctx, "migration not found in the migration history, removing it from state")
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	tflog.Trace(ctx, "read migration")

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *migrationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state MigrationResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// ModifyPlan rejects a changed query, so this only guards against a change that reached Update anyway.
	if !plan.Query.Equal(state.Query) {
		resp.Diagnostics.AddAttributeError(
			path.Root("query"),
			"Migration Query Cannot Be Changed",
			"This migration has already been applied, and applied migrations are immutable. Add a new supabase_migration resource with the new SQL.",
		)
		return
	}

	plan.Version = state.Version
	if err := updateMigration(ctx, &plan, &state, r.Client()); err != nil {
		resp.Diagnostics.AddError("Client Error", err.Error())
		return
	}

	tflog.Trace(ctx, "updated migration history entry")

	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete removes the migration from state only. The API can only roll back a migration together with every later
// one, so rolling back on destroy could undo migrations that Terraform doesn't manage.
func (r *migrationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	tflog.Info(ctx, "migration removed from state only; it stays applied and stays in the migration history")
}

// ImportState sets the IDs from an import ID of the form <project_ref>/<version>. Terraform then calls Read,
// which fills in the rest and reports a migration that doesn't exist.
func (r *migrationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectRef, version, diags := parseMigrationImportID(req.ID)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_ref"), projectRef)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("version"), version)...)
}

// parseMigrationImportID splits an import ID of the form <project_ref>/<version>, where version is digits only.
func parseMigrationImportID(importID string) (projectRef, version string, diags diag.Diagnostics) {
	const format = "'<project_ref>/<version>'"
	parts := strings.SplitN(importID, "/", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		diags.AddError("Invalid Import ID", fmt.Sprintf("Expected import ID in format %s, got: %s", format, importID))
		return "", "", diags
	}
	projectRef, version = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	if !migrationVersionPattern.MatchString(version) {
		diags.AddError("Invalid Import ID", fmt.Sprintf("Expected import ID in format %s with a numeric version, got: %s", format, importID))
		return "", "", diags
	}
	return projectRef, version, nil
}

// migrationIdempotencyKey derives the Idempotency-Key of a migration from its project, name and SQL. Because the key
// is stable, applying the same migration again after an interrupted apply is tracked as the same migration instead
// of being recorded twice.
func migrationIdempotencyKey(data *MigrationResourceModel) string {
	sum := sha256.Sum256([]byte(data.ProjectRef.ValueString() + "\x00" + data.Name.ValueString() + "\x00" + data.Query.ValueString()))
	return "terraform-" + hex.EncodeToString(sum[:])
}

// createMigration applies the migration and records its version in data.
//
// The apply endpoint returns an empty body, so the version comes from the migration history: the entry whose
// idempotency_key matches the key sent with the apply, or else the entry that appeared in the history during the apply.
func createMigration(ctx context.Context, data *MigrationResourceModel, client *api.ClientWithResponses) error {
	key := migrationIdempotencyKey(data)

	// An earlier apply may have recorded this migration without Terraform saving it, for example when the apply
	// was interrupted after the API ran the SQL. Adopting that entry avoids running the SQL a second time.
	before, err := listMigrationVersions(ctx, data.ProjectRef.ValueString(), client)
	if err != nil {
		return err
	}
	version, found, err := findMigrationVersionByIdempotencyKey(ctx, data.ProjectRef.ValueString(), key, before, client)
	if err != nil {
		return err
	}
	if found {
		tflog.Info(ctx, "migration with the same idempotency key already exists, adopting it")
		data.Version = types.StringValue(version)
		return readMigration(ctx, data, client)
	}

	body := api.V1ApplyAMigrationJSONRequestBody{Query: data.Query.ValueString()}
	if !data.Name.IsNull() && !data.Name.IsUnknown() {
		body.Name = new(data.Name.ValueString())
	}
	if !data.Rollback.IsNull() && !data.Rollback.IsUnknown() {
		body.Rollback = new(data.Rollback.ValueString())
	}
	httpResp, err := client.V1ApplyAMigrationWithResponse(ctx, data.ProjectRef.ValueString(), &api.V1ApplyAMigrationParams{IdempotencyKey: &key}, body)
	if err != nil {
		return fmt.Errorf("unable to apply migration, got error: %w", err)
	}
	if code := httpResp.StatusCode(); code != http.StatusOK && code != http.StatusCreated {
		return fmt.Errorf("unable to apply migration, got status %d: %s", code, httpResp.Body)
	}

	after, err := listMigrationVersions(ctx, data.ProjectRef.ValueString(), client)
	if err != nil {
		return err
	}
	version, found, err = findMigrationVersionByIdempotencyKey(ctx, data.ProjectRef.ValueString(), key, after, client)
	if err != nil {
		return err
	}
	if !found {
		// Some entries, such as migrations recorded by older tools, may not carry an idempotency key.
		// Then the version is the one entry that the apply added to the history.
		var added []string
		for _, v := range after {
			if !slices.Contains(before, v) {
				added = append(added, v)
			}
		}
		if len(added) != 1 {
			return fmt.Errorf("migration was applied, but its version could not be determined: %d entries were added to the migration history of project %s", len(added), data.ProjectRef.ValueString())
		}
		version = added[0]
	}
	data.Version = types.StringValue(version)

	return readMigration(ctx, data, client)
}

// listMigrationVersions returns the versions in the project's migration history, oldest first.
func listMigrationVersions(ctx context.Context, projectRef string, client *api.ClientWithResponses) ([]string, error) {
	listResp, err := client.V1ListMigrationHistoryWithResponse(ctx, projectRef)
	if err != nil {
		return nil, fmt.Errorf("unable to list migration history, got error: %w", err)
	}
	if listResp.JSON200 == nil {
		return nil, fmt.Errorf("unable to list migration history, got status %d: %s", listResp.StatusCode(), listResp.Body)
	}
	var versions []string
	for _, entry := range *listResp.JSON200 {
		versions = append(versions, entry.Version)
	}
	return versions, nil
}

// findMigrationVersionByIdempotencyKey returns the version of the history entry recorded with the given key.
func findMigrationVersionByIdempotencyKey(ctx context.Context, projectRef, key string, versions []string, client *api.ClientWithResponses) (string, bool, error) {
	// The newest entries are checked first, because the migration was just applied.
	for i := len(versions) - 1; i >= 0; i-- {
		entry, err := getMigration(ctx, projectRef, versions[i], client)
		if errs.NotFound(err) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		if entry.IdempotencyKey != nil && *entry.IdempotencyKey == key {
			return entry.Version, true, nil
		}
	}

	return "", false, nil
}

// getMigration fetches one history entry. It returns an errs.NotFoundErr when the entry does not exist.
func getMigration(ctx context.Context, projectRef, version string, client *api.ClientWithResponses) (*api.V1GetMigrationResponse, error) {
	httpResp, err := client.V1GetAMigrationWithResponse(ctx, projectRef, version)
	if err != nil {
		return nil, fmt.Errorf("unable to read migration, got error: %w", err)
	}
	if httpResp.StatusCode() == http.StatusNotFound {
		return nil, errs.NewNotFoundErr("migration", version)
	}
	if httpResp.JSON200 == nil {
		return nil, fmt.Errorf("unable to read migration, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
	}
	return httpResp.JSON200, nil
}

// readMigration reads the history entry named by data.Version into data. It returns an errs.NotFoundErr when the
// entry does not exist.
//
// query is kept as it is in state, because the API returns the SQL split into statements, which can differ from the
// configured text. After an import query is empty, so it is filled from the stored statements. rollback is handled
// the same way, except that a rollback removed from the history outside Terraform is reported as drift.
func readMigration(ctx context.Context, data *MigrationResourceModel, client *api.ClientWithResponses) error {
	entry, err := getMigration(ctx, data.ProjectRef.ValueString(), data.Version.ValueString(), client)
	if err != nil {
		return err
	}

	data.Version = types.StringValue(entry.Version)
	if entry.Name != nil {
		data.Name = types.StringValue(*entry.Name)
	} else if data.Name.IsUnknown() {
		data.Name = types.StringNull()
	}
	if data.Query.IsNull() || data.Query.IsUnknown() {
		data.Query = types.StringValue(joinMigrationStatements(entry.Statements))
	}
	switch {
	case entry.Rollback == nil || len(*entry.Rollback) == 0 || strings.Join(*entry.Rollback, "") == "":
		// No rollback is stored. A configured rollback is kept, so a difference in how the API stores it
		// doesn't cause a diff on every plan.
		if data.Rollback.IsUnknown() || entry.Rollback != nil {
			data.Rollback = types.StringNull()
		}
	case data.Rollback.IsNull() || data.Rollback.IsUnknown():
		data.Rollback = types.StringValue(joinMigrationStatements(entry.Rollback))
	}

	return nil
}

// joinMigrationStatements joins the statements stored in the migration history into one SQL string.
func joinMigrationStatements(statements *[]string) string {
	if statements == nil {
		return ""
	}
	return strings.Join(*statements, "\n")
}

// updateMigration patches the name or rollback of the history entry, without running any SQL, and reads it back.
func updateMigration(ctx context.Context, plan, state *MigrationResourceModel, client *api.ClientWithResponses) error {
	var body api.V1PatchAMigrationJSONRequestBody
	switch {
	case plan.Name.Equal(state.Name) || plan.Name.IsUnknown():
	case plan.Name.IsNull():
		// Removing name from the configuration clears it in the history entry.
		body.Name = new("")
	default:
		body.Name = new(plan.Name.ValueString())
	}
	if !plan.Rollback.Equal(state.Rollback) {
		if plan.Rollback.IsNull() || plan.Rollback.IsUnknown() {
			// Removing rollback from the configuration clears it in the history entry.
			body.Rollback = new("")
		} else {
			body.Rollback = new(plan.Rollback.ValueString())
		}
	}

	if body.Name != nil || body.Rollback != nil {
		httpResp, err := client.V1PatchAMigrationWithResponse(ctx, plan.ProjectRef.ValueString(), plan.Version.ValueString(), body)
		if err != nil {
			return fmt.Errorf("unable to update migration, got error: %w", err)
		}
		if httpResp.StatusCode() != http.StatusOK {
			return fmt.Errorf("unable to update migration, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		}
	}

	plan.Query = state.Query
	return readMigration(ctx, plan, client)
}
