package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	tfpath "github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"github.com/supabase/cli/pkg/api"

	"github.com/supabase/terraform-provider-supabase/internal/framework"
	"github.com/supabase/terraform-provider-supabase/internal/retry"
)

var (
	_ resource.Resource                     = &edgeFunctionResource{}
	_ resource.ResourceWithImportState      = &edgeFunctionResource{}
	_ resource.ResourceWithModifyPlan       = &edgeFunctionResource{}
	_ resource.ResourceWithConfigValidators = &edgeFunctionResource{}
)

// computes checksum from local files during plan phase
// to detect file content changes even when file paths haven't changed.
type localChecksumPlanModifier struct{}

func (m localChecksumPlanModifier) Description(_ context.Context) string {
	return "Computes SHA256 checksum from local source files to detect content changes."
}

func (m localChecksumPlanModifier) MarkdownDescription(_ context.Context) string {
	return "Computes SHA256 checksum from local source files to detect content changes."
}

func (m localChecksumPlanModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}

	// A bundle has its checksum already, from when the data source read the files.
	var bundle types.Object
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, tfpath.Root("bundle"), &bundle)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if bundle.IsUnknown() {
		resp.PlanValue = types.StringUnknown()
		return
	}
	if !bundle.IsNull() {
		var checksum types.String
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, tfpath.Root("bundle").AtName("checksum"), &checksum)...)
		resp.PlanValue = checksum
		return
	}

	var entrypoint types.String
	diags := req.Plan.GetAttribute(ctx, tfpath.Root("entrypoint"), &entrypoint)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	if entrypoint.IsNull() {
		return
	}

	var importMap types.String
	diags = req.Plan.GetAttribute(ctx, tfpath.Root("import_map"), &importMap)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	var staticFiles types.List
	diags = req.Plan.GetAttribute(ctx, tfpath.Root("static_files"), &staticFiles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The checksum can only be computed from files whose paths are known. When a path comes from another resource,
	// leave the checksum unknown so that it is computed when the function is deployed.
	if hasUnknownChecksumInputs(entrypoint, importMap, staticFiles) {
		resp.PlanValue = types.StringUnknown()
		return
	}

	data := &EdgeFunctionResourceModel{
		Entrypoint:  entrypoint,
		ImportMap:   importMap,
		StaticFiles: staticFiles,
	}

	checksum, checksumDiags := computeLocalChecksum(ctx, data)
	if checksumDiags.HasError() {
		resp.Diagnostics.Append(checksumDiags...)
		return
	}

	resp.PlanValue = types.StringValue(checksum)
}

func NewEdgeFunctionResource() resource.Resource {
	r := edgeFunctionResource{}
	r.SetName("edge_function")
	return &r
}

type edgeFunctionResource struct {
	framework.ResourceWithConfigure
}

type EdgeFunctionResourceModel struct {
	ProjectRef  types.String `tfsdk:"project_ref"`
	Slug        types.String `tfsdk:"slug"`
	Name        types.String `tfsdk:"name"`
	Entrypoint  types.String `tfsdk:"entrypoint"`
	ImportMap   types.String `tfsdk:"import_map"`
	StaticFiles types.List   `tfsdk:"static_files"`
	Bundle      types.Object `tfsdk:"bundle"`
	VerifyJwt   types.Bool   `tfsdk:"verify_jwt"`

	Id            types.String `tfsdk:"id"`
	Version       types.Int64  `tfsdk:"version"`
	Status        types.String `tfsdk:"status"`
	Checksum      types.String `tfsdk:"checksum"`
	LocalChecksum types.String `tfsdk:"local_checksum"`
	CreatedAt     types.Int64  `tfsdk:"created_at"`
	UpdatedAt     types.Int64  `tfsdk:"updated_at"`
}

type functionMetadata struct {
	EntrypointPath string   `json:"entrypoint_path"`
	Name           string   `json:"name"`
	ImportMapPath  *string  `json:"import_map_path,omitempty"`
	StaticPatterns []string `json:"static_patterns,omitempty"`
	VerifyJwt      *bool    `json:"verify_jwt,omitempty"`
}

type bundleMetadata struct {
	EntrypointPath string `json:"deno2_entrypoint_path,omitempty"`
}

func getPartPath(header textproto.MIMEHeader) string {
	if relPath := header.Get("Supabase-Path"); relPath != "" {
		return relPath
	}
	cd := header.Get("Content-Disposition")
	if cd == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(cd)
	if err != nil {
		return ""
	}
	return params["filename"]
}

func (r *edgeFunctionResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(tfpath.MatchRoot("entrypoint"), tfpath.MatchRoot("bundle")),
		resourcevalidator.Conflicting(tfpath.MatchRoot("bundle"), tfpath.MatchRoot("import_map")),
		resourcevalidator.Conflicting(tfpath.MatchRoot("bundle"), tfpath.MatchRoot("static_files")),
	}
}

func (r *edgeFunctionResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Deploys a [Supabase Edge Function](https://supabase.com/docs/guides/functions) from source files on the machine running Terraform. Terraform uploads the function's files to the project and redeploys whenever their contents change.\n\n" +
			"Set `bundle` to a `supabase_edge_function_bundle` data source to upload the files the entrypoint imports. Files the function reads at runtime must be listed in the data source's `include`. Alternatively, set `entrypoint`, with `import_map` and `static_files`, to upload exactly those files.\n\n" +
			"Relative paths resolve against the directory Terraform is run from, not the module's directory. Use `${path.module}` to make them independent of where Terraform runs. The files must exist when Terraform plans, so a plan fails if one is missing. If a path comes from another resource and isn't known until apply, the file only has to exist when the function is deployed.\n\n" +
			"Terraform doesn't check the deployment `status` after uploading.",

		Attributes: map[string]schema.Attribute{
			"project_ref": schema.StringAttribute{
				MarkdownDescription: "Reference ID of the project to deploy the function to, for example `abcdefghijklmnopqrst`. Find it in the dashboard under **Project Settings** > **General**, or use the `id` of a `supabase_project`. Changing it deletes the function from the old project and deploys it to the new one.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"slug": schema.StringAttribute{
				MarkdownDescription: "Identifier of the function, which also becomes its URL path: `https://<project_ref>.supabase.co/functions/v1/<slug>`. It must start with a letter and contain only letters, digits, hyphens and underscores. Changing it deletes the function and deploys a new one under the new slug, which changes the function's URL.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name shown in the dashboard. Defaults to `slug` when you don't set it. If you set it and later remove it, the previous name is kept. Changing it updates the function in place.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"entrypoint": schema.StringAttribute{
				MarkdownDescription: "Path to the function's entrypoint file, for example `supabase/functions/hello/index.ts`. Only the file's base name is uploaded, so the entrypoint is deployed at the root of the function, and the modules it imports aren't uploaded unless `static_files` matches them. Set either `entrypoint` or `bundle`. Changing the path or the contents redeploys the function in place.",
				Optional:            true,
			},
			"import_map": schema.StringAttribute{
				MarkdownDescription: "Path to a [Deno import map](https://supabase.com/docs/guides/functions/dependencies) JSON file. Like the entrypoint, only its base name is uploaded. Changing the path or the contents redeploys the function in place.",
				Optional:            true,
			},
			"static_files": schema.ListAttribute{
				MarkdownDescription: "Glob patterns for extra files to upload with the function, such as templates or JSON data, for example `[\"${path.module}/functions/hello/*.json\"]`. Patterns use Go's [`filepath.Match`](https://pkg.go.dev/path/filepath#Match) syntax, so `**` isn't supported, and a pattern that matches no files is silently ignored. Each matching file is uploaded under its full relative path. Modules that the entrypoint imports are not uploaded unless they match a pattern here, and a deployment that needs a module that wasn't uploaded fails with a bundling error. Changing the matched files or their contents redeploys the function in place.",
				Optional:            true,
				ElementType:         types.StringType,
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
				},
			},
			"bundle": schema.SingleNestedAttribute{
				MarkdownDescription: "The function's files, from a `supabase_edge_function_bundle` data source, e.g.: `bundle = data.supabase_edge_function_bundle.hello`. The files are uploaded under their paths relative to the data source's `source_dir`. Set either `bundle` or `entrypoint`. Changing the files or their contents redeploys the function in place.",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"source_dir": schema.StringAttribute{
						MarkdownDescription: edgeFunctionBundleSourceDirDescription,
						Required:            true,
					},
					"entrypoint": schema.StringAttribute{
						MarkdownDescription: edgeFunctionBundleEntrypointDescription,
						Required:            true,
					},
					"include": schema.ListAttribute{
						MarkdownDescription: edgeFunctionBundleIncludeDescription,
						Optional:            true,
						ElementType:         types.StringType,
					},
					"import_map": schema.StringAttribute{
						MarkdownDescription: edgeFunctionBundleImportMapDescription,
						Optional:            true,
					},
					"files": schema.SetAttribute{
						MarkdownDescription: edgeFunctionBundleFilesDescription,
						Required:            true,
						ElementType:         types.StringType,
					},
					"checksum": schema.StringAttribute{
						MarkdownDescription: edgeFunctionBundleChecksumDescription,
						Required:            true,
					},
				},
			},
			"verify_jwt": schema.BoolAttribute{
				MarkdownDescription: "Whether incoming requests must carry a valid JWT. Set it to `false` for functions that are called without a Supabase JWT, such as webhook receivers that verify requests themselves. If you leave it out, a new function requires a JWT and an existing function keeps its current setting, including a change you made in the dashboard. Removing the argument stops Terraform managing the setting and keeps the last known value. Changing it deploys a new version of the function.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseNonNullStateForUnknown(),
				},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "Unique ID of the function, assigned by Supabase.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"version": schema.Int64Attribute{
				MarkdownDescription: "Deployed version number. Supabase increments it each time the function is deployed.",
				Computed:            true,
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "Status of the function as reported by Supabase, for example `ACTIVE`. Terraform records it but doesn't wait for or check it.",
				Computed:            true,
			},
			"checksum": schema.StringAttribute{
				MarkdownDescription: "SHA-256 checksum of the bundle that Supabase stored for the deployed function.",
				Computed:            true,
			},
			"local_checksum": schema.StringAttribute{
				MarkdownDescription: "SHA-256 checksum of the local entrypoint, import map and static files, including their paths, or the `checksum` of `bundle`. Terraform compares it with the saved value on each plan and redeploys the function when it differs, so moving a file redeploys it too. It is empty after an import until the first apply, and shows as known after apply in a plan when a file path comes from another resource.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					localChecksumPlanModifier{},
				},
			},
			"created_at": schema.Int64Attribute{
				MarkdownDescription: "When the function was created, in milliseconds since the Unix epoch.",
				Computed:            true,
			},
			"updated_at": schema.Int64Attribute{
				MarkdownDescription: "When the function was last deployed, in milliseconds since the Unix epoch.",
				Computed:            true,
			},
		},
	}
}

// ModifyPlan marks the values that a deployment changes as unknown when the local files differ from the deployed
// ones. The framework only does that by itself when the configuration changes, and editing a file or importing a
// function leaves the configuration as it was.
func (r *edgeFunctionResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// Creating and destroying need no help.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	var planned, prior types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, tfpath.Root("local_checksum"), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, tfpath.Root("local_checksum"), &prior)...)
	if resp.Diagnostics.HasError() || planned.Equal(prior) {
		return
	}

	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, tfpath.Root("version"), types.Int64Unknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, tfpath.Root("status"), types.StringUnknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, tfpath.Root("checksum"), types.StringUnknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, tfpath.Root("updated_at"), types.Int64Unknown())...)
}

func (r *edgeFunctionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data EdgeFunctionResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(deployEdgeFunction(ctx, &data, r.Client())...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Trace(ctx, "create edge function")

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *edgeFunctionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data EdgeFunctionResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Trace(ctx, "read edge function")

	found, diags := readEdgeFunction(ctx, &data, r.Client())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// If resource was deleted out-of-band, remove from state
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *edgeFunctionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data EdgeFunctionResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(deployEdgeFunction(ctx, &data, r.Client())...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Trace(ctx, "update edge function")

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *edgeFunctionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data EdgeFunctionResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(deleteEdgeFunction(ctx, &data, r.Client())...)
	if resp.Diagnostics.HasError() {
		return
	}

	tflog.Trace(ctx, "delete edge function")
}

func (r *edgeFunctionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		resp.Diagnostics.AddError(
			"Invalid Import ID",
			fmt.Sprintf("Expected import ID in format 'project_ref/slug', got: %s", req.ID),
		)
		return
	}

	projectRef := parts[0]
	slug := parts[1]

	if slug == "." || slug == ".." || slug != filepath.Base(slug) || strings.ContainsAny(slug, `/\`) {
		resp.Diagnostics.AddError(
			"Invalid Import ID",
			fmt.Sprintf("Function slug contains path separators or traversal segments: %q", slug),
		)
		return
	}

	data := EdgeFunctionResourceModel{
		ProjectRef: types.StringValue(projectRef),
		Slug:       types.StringValue(slug),
		Bundle:     types.ObjectNull(edgeFunctionBundleAttrTypes),
	}

	httpResp, err := r.Client().V1GetAFunctionWithResponse(ctx, projectRef, slug)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read edge function, got error: %s", err))
		return
	}

	if httpResp.StatusCode() == http.StatusNotFound {
		resp.Diagnostics.AddError("Resource Not Found",
			fmt.Sprintf("Edge function %s/%s does not exist", projectRef, slug))
		return
	}

	if httpResp.JSON200 == nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read edge function, got status %d: %s", httpResp.StatusCode(), httpResp.Body))
		return
	}

	result := httpResp.JSON200
	data.Id = types.StringValue(result.Id)
	data.Name = types.StringValue(result.Name)
	data.Version = types.Int64Value(int64(result.Version))
	data.Status = types.StringValue(string(result.Status))
	if result.VerifyJwt != nil {
		data.VerifyJwt = types.BoolValue(*result.VerifyJwt)
	}
	if result.EzbrSha256 != nil {
		data.Checksum = types.StringValue(*result.EzbrSha256)
	} else {
		data.Checksum = types.StringNull()
	}
	data.CreatedAt = types.Int64Value(result.CreatedAt)
	data.UpdatedAt = types.Int64Value(result.UpdatedAt)

	outputDir := filepath.Join(".", "supabase", "functions", slug)
	downloadDiags := downloadFunctionSource(ctx, &data, outputDir, r.Client(), result.EntrypointPath, result.ImportMapPath)
	if downloadDiags.HasError() {
		detail := "unknown error"
		for _, d := range downloadDiags {
			if d.Severity() == diag.SeverityError {
				detail = d.Detail()
				break
			}
		}
		resp.Diagnostics.Append(diag.NewWarningDiagnostic(
			"Source Download Unavailable",
			fmt.Sprintf("Could not download function source code: %s. "+
				"Import succeeded with metadata only. "+
				"Use 'supabase functions download' to obtain source files, then update your Terraform config.",
				detail),
		))
		data.Entrypoint = types.StringNull()
		data.ImportMap = types.StringNull()
	}

	// Cannot reconstruct from download
	data.StaticFiles = types.ListNull(types.StringType)
	data.LocalChecksum = types.StringNull()

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func deployEdgeFunction(ctx context.Context, data *EdgeFunctionResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	if !data.Bundle.IsNull() {
		return deployEdgeFunctionBundle(ctx, data, client)
	}

	entrypoint := data.Entrypoint.ValueString()

	// Compute local checksum before deployment
	localChecksum, diags := computeLocalChecksum(ctx, data)
	if diags.HasError() {
		return diags
	}
	data.LocalChecksum = types.StringValue(localChecksum)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	entrypointContent, err := os.ReadFile(entrypoint)
	if err != nil {
		msg := fmt.Sprintf("Unable to read entrypoint file %s, got error: %s", entrypoint, err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	entrypointPart, err := writer.CreateFormFile("file", filepath.Base(entrypoint))
	if err != nil {
		msg := fmt.Sprintf("Unable to create form file for entrypoint, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if _, err := entrypointPart.Write(entrypointContent); err != nil {
		msg := fmt.Sprintf("Unable to write entrypoint content, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	var importMapPath *string
	if !data.ImportMap.IsNull() && !data.ImportMap.IsUnknown() {
		importMapFile := data.ImportMap.ValueString()
		importMapContent, err := os.ReadFile(importMapFile)
		if err != nil {
			msg := fmt.Sprintf("Unable to read import map file %s, got error: %s", importMapFile, err)
			return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
		}

		importMapPart, err := writer.CreateFormFile("file", filepath.Base(importMapFile))
		if err != nil {
			msg := fmt.Sprintf("Unable to create form file for import map, got error: %s", err)
			return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
		}
		if _, err := importMapPart.Write(importMapContent); err != nil {
			msg := fmt.Sprintf("Unable to write import map content, got error: %s", err)
			return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
		}
		importMapPath = &importMapFile
	}

	var staticPatterns []string
	if !data.StaticFiles.IsNull() && !data.StaticFiles.IsUnknown() {
		patterns, diags := staticFilePatterns(ctx, data.StaticFiles)
		if diags.HasError() {
			return diags
		}

		for _, pattern := range patterns {
			matches, err := filepath.Glob(pattern)
			if err != nil {
				msg := fmt.Sprintf("Invalid glob pattern %s, got error: %s", pattern, err)
				return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
			}

			for _, match := range matches {
				info, err := os.Stat(match)
				if err != nil || info.IsDir() {
					continue
				}

				content, err := os.ReadFile(match)
				if err != nil {
					msg := fmt.Sprintf("Unable to read static file %s, got error: %s", match, err)
					return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
				}

				part, err := writer.CreateFormFile("file", match)
				if err != nil {
					msg := fmt.Sprintf("Unable to create form file for static file %s, got error: %s", match, err)
					return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
				}
				if _, err := part.Write(content); err != nil {
					msg := fmt.Sprintf("Unable to write static file content %s, got error: %s", match, err)
					return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
				}
			}
		}
		staticPatterns = patterns
	}

	meta := functionMetadata{
		EntrypointPath: filepath.Base(entrypoint),
	}
	if importMapPath != nil {
		basePath := filepath.Base(*importMapPath)
		meta.ImportMapPath = &basePath
	}
	if len(staticPatterns) > 0 {
		meta.StaticPatterns = staticPatterns
	}
	return submitEdgeFunction(ctx, data, client, writer, body, meta)
}

// Uploads the files of a bundle under their names, after checking that they haven't changed
// since the data source read them.
func deployEdgeFunctionBundle(ctx context.Context, data *EdgeFunctionResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	bundle, diags := readEdgeFunctionBundle(ctx, data.Bundle)
	if diags.HasError() {
		return diags
	}
	data.LocalChecksum = types.StringValue(bundle.Checksum())

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	for _, name := range bundle.Names() {
		part, err := writer.CreateFormFile("file", name)
		if err != nil {
			msg := fmt.Sprintf("Unable to create form file for %s, got error: %s", name, err)
			return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
		}
		if _, err := part.Write(bundle.Files[name]); err != nil {
			msg := fmt.Sprintf("Unable to write the content of %s, got error: %s", name, err)
			return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
		}
	}

	meta := functionMetadata{
		EntrypointPath: bundle.Entrypoint,
		StaticPatterns: bundle.StaticPatterns(),
	}
	if bundle.ImportMap != "" {
		meta.ImportMapPath = &bundle.ImportMap
	}
	return submitEdgeFunction(ctx, data, client, writer, body, meta)
}

// Reads the files that the bundle data source listed, and fails if they changed since.
func readEdgeFunctionBundle(ctx context.Context, value types.Object) (*edgeFunctionBundle, diag.Diagnostics) {
	var model EdgeFunctionBundleModel
	if diags := value.As(ctx, &model, basetypes.ObjectAsOptions{}); diags.HasError() {
		return nil, diags
	}
	var names []string
	if diags := model.Files.ElementsAs(ctx, &names, false); diags.HasError() {
		return nil, diags
	}
	include, diags := bundleIncludePatterns(ctx, model.Include)
	if diags.HasError() {
		return nil, diags
	}

	sourceDir := model.SourceDir.ValueString()
	bundle := &edgeFunctionBundle{
		Entrypoint: model.Entrypoint.ValueString(),
		ImportMap:  model.ImportMap.ValueString(),
		Files:      make(map[string][]byte, len(names)),
	}
	if entrypoint, err := bundleName(bundle.Entrypoint); err == nil {
		bundle.Entrypoint = entrypoint
	}
	for _, pattern := range include {
		if segments, err := parseBundlePattern(pattern); err == nil {
			bundle.Include = append(bundle.Include, strings.Join(segments, "/"))
		}
	}
	for _, name := range names {
		content, err := os.ReadFile(filepath.Join(sourceDir, filepath.FromSlash(name)))
		if err != nil {
			msg := fmt.Sprintf("Unable to read %s from the bundle, got error: %s. Run terraform apply again to bundle the function's current files.", name, err)
			return nil, diag.Diagnostics{diag.NewAttributeErrorDiagnostic(tfpath.Root("bundle"), "Bundle Changed", msg)}
		}
		bundle.Files[name] = content
	}
	if bundle.Checksum() != model.Checksum.ValueString() {
		msg := "The function's files changed after Terraform read them with the supabase_edge_function_bundle data source. Run terraform apply again to deploy the current files."
		return nil, diag.Diagnostics{diag.NewAttributeErrorDiagnostic(tfpath.Root("bundle"), "Bundle Changed", msg)}
	}
	return bundle, nil
}

const (
	// Part of the API's message for a deploy that conflicts with another one.
	concurrentDeployMessage = "deployed concurrently by another request"

	// edgeFunctionDeployTimeout is how long a deploy is retried after those
	// message. It also cancels a request in flight, so it leaves ample time for
	// the API to bundle the function.
	edgeFunctionDeployTimeout = 5 * time.Minute
)

// Finishes the multipart body with the function's metadata, deploys it, and saves the result.
func submitEdgeFunction(ctx context.Context, data *EdgeFunctionResourceModel, client *api.ClientWithResponses, writer *multipart.Writer, body *bytes.Buffer, meta functionMetadata) diag.Diagnostics {
	projectRef := data.ProjectRef.ValueString()
	slug := data.Slug.ValueString()

	meta.Name = data.Name.ValueString()
	if meta.Name == "" {
		meta.Name = slug
	}
	if !data.VerifyJwt.IsNull() && !data.VerifyJwt.IsUnknown() {
		meta.VerifyJwt = data.VerifyJwt.ValueBoolPointer()
	}

	metadataBytes, err := json.Marshal(meta)
	if err != nil {
		msg := fmt.Sprintf("Unable to marshal metadata, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if err := writer.WriteField("metadata", string(metadataBytes)); err != nil {
		msg := fmt.Sprintf("Unable to write metadata, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if err := writer.Close(); err != nil {
		msg := fmt.Sprintf("Unable to close multipart writer, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	params := &api.V1DeployAFunctionParams{
		Slug: &slug,
	}

	var httpResp *api.V1DeployAFunctionResponse
	// The API answers 409 Conflict when another deployment of the function gets
	// in the way, which can happen soon after an earlier deploy. It asks for the
	// request to be retried, and it saves nothing before answering, so sending
	// the same deploy again is safe.
	err = retry.WhenErrMessageContains(ctx, edgeFunctionDeployTimeout, func(ctx context.Context) error {
		var err error
		httpResp, err = client.V1DeployAFunctionWithBodyWithResponse(
			ctx,
			projectRef,
			params,
			writer.FormDataContentType(),
			bytes.NewReader(body.Bytes()),
		)
		if err != nil {
			return fmt.Errorf("unable to deploy edge function, got error: %w", err)
		}
		if httpResp.JSON201 == nil {
			return fmt.Errorf("unable to deploy edge function, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		}
		return nil
	}, concurrentDeployMessage)
	if err != nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", err.Error())}
	}

	result := httpResp.JSON201
	data.Id = types.StringValue(result.Id)
	data.Name = types.StringValue(result.Name)
	data.Version = types.Int64Value(int64(result.Version))
	data.Status = types.StringValue(string(result.Status))
	if result.VerifyJwt != nil {
		data.VerifyJwt = types.BoolValue(*result.VerifyJwt)
	} else if data.VerifyJwt.IsUnknown() {
		data.VerifyJwt = types.BoolNull()
	}
	if result.EzbrSha256 != nil {
		data.Checksum = types.StringValue(*result.EzbrSha256)
	} else {
		data.Checksum = types.StringNull()
	}
	if result.CreatedAt != nil {
		data.CreatedAt = types.Int64Value(*result.CreatedAt)
	}
	if result.UpdatedAt != nil {
		data.UpdatedAt = types.Int64Value(*result.UpdatedAt)
	}

	return nil
}

func readEdgeFunction(ctx context.Context, data *EdgeFunctionResourceModel, client *api.ClientWithResponses) (bool, diag.Diagnostics) {
	projectRef := data.ProjectRef.ValueString()
	slug := data.Slug.ValueString()

	httpResp, err := client.V1GetAFunctionWithResponse(ctx, projectRef, slug)
	if err != nil {
		msg := fmt.Sprintf("Unable to read edge function, got error: %s", err)
		return false, diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if httpResp.StatusCode() == http.StatusNotFound {
		tflog.Trace(ctx, fmt.Sprintf("edge function not found: %s/%s", projectRef, slug))
		return false, nil
	}

	if httpResp.JSON200 == nil {
		msg := fmt.Sprintf("Unable to read edge function, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return false, diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	result := httpResp.JSON200
	data.Id = types.StringValue(result.Id)
	data.Name = types.StringValue(result.Name)
	data.Version = types.Int64Value(int64(result.Version))
	data.Status = types.StringValue(string(result.Status))
	if result.VerifyJwt != nil {
		data.VerifyJwt = types.BoolValue(*result.VerifyJwt)
	}
	if result.EzbrSha256 != nil {
		data.Checksum = types.StringValue(*result.EzbrSha256)
	} else {
		data.Checksum = types.StringNull()
	}
	data.CreatedAt = types.Int64Value(result.CreatedAt)
	data.UpdatedAt = types.Int64Value(result.UpdatedAt)

	return true, nil
}

func deleteEdgeFunction(ctx context.Context, data *EdgeFunctionResourceModel, client *api.ClientWithResponses) diag.Diagnostics {
	projectRef := data.ProjectRef.ValueString()
	slug := data.Slug.ValueString()

	httpResp, err := client.V1DeleteAFunctionWithResponse(ctx, projectRef, slug)
	if err != nil {
		msg := fmt.Sprintf("Unable to delete edge function, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if httpResp.StatusCode() == http.StatusNotFound {
		tflog.Trace(ctx, fmt.Sprintf("edge function already deleted: %s/%s", projectRef, slug))
		return nil
	}

	if httpResp.StatusCode() != http.StatusOK {
		msg := fmt.Sprintf("Unable to delete edge function, got status %d: %s", httpResp.StatusCode(), httpResp.Body)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	return nil
}

func downloadFunctionSource(ctx context.Context, data *EdgeFunctionResourceModel, outputDir string, client *api.ClientWithResponses, apiEntrypointPath, apiImportMapPath *string) diag.Diagnostics {
	projectRef := data.ProjectRef.ValueString()
	slug := data.Slug.ValueString()

	httpResp, err := client.V1GetAFunctionBody(ctx, projectRef, slug, func(ctx context.Context, req *http.Request) error {
		req.Header.Set("Accept", "multipart/form-data")
		return nil
	})
	if err != nil {
		msg := fmt.Sprintf("Unable to download function body, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(httpResp.Body, 4096))
		msg := fmt.Sprintf("Unable to download function body, got status %d: %s", httpResp.StatusCode, string(body))
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	mediaType, params, err := mime.ParseMediaType(httpResp.Header.Get("Content-Type"))
	if err != nil {
		msg := fmt.Sprintf("Unable to parse Content-Type, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	if !strings.HasPrefix(mediaType, "multipart/") {
		msg := fmt.Sprintf("Unable to download function body, expected multipart response got %s", mediaType)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	mr := multipart.NewReader(httpResp.Body, params["boundary"])
	form, err := mr.ReadForm(10 << 20)
	if err != nil {
		msg := fmt.Sprintf("Unable to read multipart form, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	defer func() {
		_ = form.RemoveAll()
	}()

	meta := bundleMetadata{}
	if metaParts, ok := form.Value["metadata"]; ok {
		for _, part := range metaParts {
			if err := json.Unmarshal([]byte(part), &meta); err != nil {
				tflog.Warn(ctx, fmt.Sprintf("unable to parse bundle metadata: %s", err))
			} else {
				break
			}
		}
	}

	entrypointPath := meta.EntrypointPath

	if entrypointPath == "" && apiEntrypointPath != nil && *apiEntrypointPath != "" {
		parsed, err := url.Parse(*apiEntrypointPath)
		if err == nil {
			entrypointPath = parsed.Path
		}
	}

	if entrypointPath == "" {
		msg := "Unable to determine entrypoint path from bundle or API metadata"
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	entrypointBase := filepath.Base(filepath.Clean(filepath.FromSlash(entrypointPath)))
	if entrypointBase == "." || entrypointBase == ".." || entrypointBase == string(filepath.Separator) {
		msg := fmt.Sprintf("Unable to download function source, invalid entrypoint path: %q", entrypointPath)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	tflog.Debug(ctx, fmt.Sprintf("using entrypoint path: %s", entrypointPath))

	// Create parent of output dir (ensures same filesystem for os.Rename).
	// outputDir itself is created by renaming tempDir into it.
	if err := os.MkdirAll(filepath.Dir(outputDir), 0o755); err != nil {
		msg := fmt.Sprintf("Unable to create output parent directory, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	absParentDir, err := filepath.Abs(filepath.Dir(outputDir))
	if err != nil {
		msg := fmt.Sprintf("Unable to resolve output directory, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	tempDir, err := os.MkdirTemp(absParentDir, ".tf-import-*")
	if err != nil {
		msg := fmt.Sprintf("Unable to create temp directory, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	defer os.RemoveAll(tempDir)

	tempRoot, err := os.OpenRoot(tempDir)
	if err != nil {
		msg := fmt.Sprintf("Unable to open temp directory root, got error: %s", err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	defer tempRoot.Close()

	for _, fileHeaders := range form.File {
		for _, fh := range fileHeaders {
			partPath := getPartPath(fh.Header)
			if partPath == "" {
				tflog.Debug(ctx, fmt.Sprintf("skipping file with empty path: %s", fh.Filename))
				continue
			}

			relPath, err := filepath.Rel(filepath.FromSlash(entrypointPath), filepath.FromSlash(partPath))
			if err != nil {
				tflog.Warn(ctx, fmt.Sprintf("filepath.Rel failed for %s: %s, using fallback", partPath, err))
				relPath = filepath.FromSlash(path.Join("..", partPath))
			}

			tempRelPath := filepath.Join(entrypointBase, relPath)
			if !filepath.IsLocal(tempRelPath) {
				tflog.Info(ctx, fmt.Sprintf("skipping file outside output directory: bundle path %s resolved to %s", partPath, tempRelPath))
				continue
			}
			if err := tempRoot.MkdirAll(filepath.Dir(tempRelPath), 0o755); err != nil {
				msg := fmt.Sprintf("Unable to create temp directory for %s, got error: %s", tempRelPath, err)
				return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
			}
			src, err := fh.Open()
			if err != nil {
				msg := fmt.Sprintf("Unable to open multipart file %s, got error: %s", fh.Filename, err)
				return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
			}
			dst, err := tempRoot.OpenFile(tempRelPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if err != nil {
				src.Close()
				msg := fmt.Sprintf("Unable to create temp file %s, got error: %s", tempRelPath, err)
				return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
			}
			_, copyErr := io.Copy(dst, src)
			src.Close()
			closeErr := dst.Close()
			if copyErr != nil {
				msg := fmt.Sprintf("Unable to write temp file %s, got error: %s", tempRelPath, copyErr)
				return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
			}
			if closeErr != nil {
				msg := fmt.Sprintf("Unable to close temp file %s, got error: %s", tempRelPath, closeErr)
				return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
			}
		}
	}

	// Preflight collision check — verify destination directory doesn't exist
	if _, err := os.Stat(outputDir); err == nil {
		msg := fmt.Sprintf("Unable to download function source, directory already exists: %s. "+
			"Delete the directory or use 'supabase functions download' to refresh", outputDir)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	// Move entire directory tree atomically from temp to final destination
	if err := os.Rename(tempDir, outputDir); err != nil {
		msg := fmt.Sprintf("Unable to move downloaded directory to %s, got error: %s", outputDir, err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	// Set state fields
	entrypointLocal := filepath.Clean(filepath.Join(outputDir, entrypointBase))
	if info, err := os.Stat(entrypointLocal); err != nil { //nolint:gosec // G703: read-only stat; entrypointBase is validated, outputDir is user-configured
		msg := fmt.Sprintf("Unable to find entrypoint file after download %s, got error: %s", entrypointLocal, err)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	} else if !info.Mode().IsRegular() {
		msg := fmt.Sprintf("Entrypoint is not a regular file: %s", entrypointLocal)
		return diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}
	data.Entrypoint = types.StringValue(entrypointLocal)

	if apiImportMapPath != nil && *apiImportMapPath != "" {
		parsed, err := url.Parse(*apiImportMapPath)
		if err == nil && parsed.Path != "" {
			importMapRelPath, relErr := filepath.Rel(filepath.FromSlash(entrypointPath), filepath.FromSlash(parsed.Path))
			if relErr != nil {
				importMapRelPath = filepath.FromSlash(path.Join("..", parsed.Path))
			}
			importMapLocal := filepath.Clean(filepath.Join(outputDir, entrypointBase, importMapRelPath))
			if _, err := os.Stat(importMapLocal); err == nil { //nolint:gosec // G703: read-only stat; components are validated
				data.ImportMap = types.StringValue(importMapLocal)
			} else {
				data.ImportMap = types.StringNull()
			}
		} else {
			data.ImportMap = types.StringNull()
		}
	} else {
		data.ImportMap = types.StringNull()
	}

	tflog.Info(ctx, fmt.Sprintf("downloaded function source to %s", outputDir))
	return nil
}

// hasUnknownChecksumInputs reports whether any file path that goes into the local checksum is unknown.
func hasUnknownChecksumInputs(entrypoint, importMap types.String, staticFiles types.List) bool {
	if entrypoint.IsUnknown() || importMap.IsUnknown() || staticFiles.IsUnknown() {
		return true
	}
	return slices.ContainsFunc(staticFiles.Elements(), func(v attr.Value) bool { return v.IsUnknown() })
}

// staticFilePatterns returns the configured static_files patterns. It skips null
// elements, such as from `var.enabled ? "templates/*.html" : null`.
func staticFilePatterns(ctx context.Context, files types.List) ([]string, diag.Diagnostics) {
	var values []types.String
	diags := files.ElementsAs(ctx, &values, false)
	if diags.HasError() {
		return nil, diags
	}

	var patterns []string
	for _, value := range values {
		if !value.IsNull() && !value.IsUnknown() {
			patterns = append(patterns, value.ValueString())
		}
	}
	return patterns, diags
}

// Computes a SHA256 checksum of all local source files.
func computeLocalChecksum(ctx context.Context, data *EdgeFunctionResourceModel) (string, diag.Diagnostics) {
	hasher := sha256.New()

	addFile := func(path string) error {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		hasher.Write([]byte(path))
		hasher.Write([]byte{0})
		hasher.Write(content)
		hasher.Write([]byte{0})
		return nil
	}

	entrypoint := data.Entrypoint.ValueString()
	if err := addFile(entrypoint); err != nil {
		msg := fmt.Sprintf("Unable to read entrypoint file for checksum, got error: %s", err)
		return "", diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
	}

	if !data.ImportMap.IsNull() && !data.ImportMap.IsUnknown() {
		importMapFile := data.ImportMap.ValueString()
		if err := addFile(importMapFile); err != nil {
			msg := fmt.Sprintf("Unable to read import map file for checksum, got error: %s", err)
			return "", diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
		}
	}

	if !data.StaticFiles.IsNull() && !data.StaticFiles.IsUnknown() {
		patterns, diags := staticFilePatterns(ctx, data.StaticFiles)
		if diags.HasError() {
			return "", diags
		}

		var allFiles []string
		for _, pattern := range patterns {
			matches, err := filepath.Glob(pattern)
			if err != nil {
				msg := fmt.Sprintf("Invalid glob pattern %s, got error: %s", pattern, err)
				return "", diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
			}
			for _, match := range matches {
				info, err := os.Stat(match)
				if err != nil || info.IsDir() {
					continue
				}
				allFiles = append(allFiles, match)
			}
		}

		sort.Strings(allFiles)

		for _, file := range allFiles {
			if err := addFile(file); err != nil {
				msg := fmt.Sprintf("Unable to read static file for checksum, got error: %s", err)
				return "", diag.Diagnostics{diag.NewErrorDiagnostic("Client Error", msg)}
			}
		}
	}

	return hex.EncodeToString(hasher.Sum(nil)), nil
}
