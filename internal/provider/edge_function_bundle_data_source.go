package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/supabase/terraform-provider-supabase/internal/framework"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ datasource.DataSource = &edgeFunctionBundleDataSource{}

func NewEdgeFunctionBundleDataSource() datasource.DataSource {
	d := edgeFunctionBundleDataSource{}
	d.SetName("edge_function_bundle")
	return &d
}

// Defines the data source implementation.
type edgeFunctionBundleDataSource struct {
	framework.DataSourceWithConfigure
}

// Describes the data source data model.
type EdgeFunctionBundleModel struct {
	SourceDir  types.String `tfsdk:"source_dir"`
	Entrypoint types.String `tfsdk:"entrypoint"`
	Include    types.List   `tfsdk:"include"`
	ImportMap  types.String `tfsdk:"import_map"`
	Files      types.Set    `tfsdk:"files"`
	Checksum   types.String `tfsdk:"checksum"`
}

var edgeFunctionBundleAttrTypes = map[string]attr.Type{
	"source_dir": types.StringType,
	"entrypoint": types.StringType,
	"include":    types.ListType{ElemType: types.StringType},
	"import_map": types.StringType,
	"files":      types.SetType{ElemType: types.StringType},
	"checksum":   types.StringType,
}

const (
	edgeFunctionBundleSourceDirDescription  = "Directory that the function's files are uploaded relative to. Usually `${path.module}/supabase/functions`. Every file the function imports must be inside it, so a function that imports `../_shared/cors.ts` needs the directory that holds both. Relative paths resolve against the directory Terraform is run from."
	edgeFunctionBundleEntrypointDescription = "Path of the function's entrypoint relative to `source_dir`, e.g. `hello/index.ts`."
	edgeFunctionBundleIncludeDescription    = "Patterns for files the function reads at runtime, e.g. templates or data files, relative to `source_dir`. E.g. `[\"hello/templates/**\"]`. Patterns use the syntax of Go's [`path.Match`](https://pkg.go.dev/path#Match) for each path segment, and `**` matches any number of directories. Wildcards skip files and directories whose names start with `.`, such as `.env`, unless the pattern segment starts with `.` too. Code files that match are scanned for imports like the entrypoint, so their imports must resolve. Matched files ending in `.json`, `.js`, `.jsx`, `.ts` or `.tsx`, files with no extension, and files with spaces or non-ASCII characters in their names can't currently be read at runtime. Import JSON instead of reading it. See also the [limits of API deploys](https://supabase.com/docs/guides/functions/limits)."
	edgeFunctionBundleImportMapDescription  = "Path relative to `source_dir` of the `deno.json` or `deno.jsonc` in the entrypoint's directory, which is uploaded as the function's import map. Null when there isn't one."
	edgeFunctionBundleFilesDescription      = "Paths relative to `source_dir` of every file in the bundle: the entrypoint, the import map with the `deno.lock` next to it, the local modules imported directly or through other modules, and the files matching `include`."
	edgeFunctionBundleChecksumDescription   = "SHA-256 checksum of the bundle's file names and contents, the entrypoint, the import map and `include`."
)

func (d *edgeFunctionBundleDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Collects the files of an [Edge Function](https://supabase.com/docs/guides/functions) for `supabase_edge_function` to deploy. Pass the whole data source to the resource's `bundle` argument.\n\n" +
			"Starting from the entrypoint, it follows local imports, re-exports, dynamic imports with a literal path, and imports of JSON and other files through relative paths and the import map. Modules imported with `npm:`, `jsr:`, `node:` or `https:` specifiers are left to the platform, which downloads them when the function is deployed. The `deno.json` or `deno.jsonc` in the entrypoint's directory is uploaded as the import map with `deno.lock` next to it. If it has neither `imports` nor `scopes`, the file its `importMap` names is uploaded and used to resolve imports.\n\n" +
			"Imports are read as follows: `import type` declarations are skipped, while unused imports and imports with inline `type` modifiers, such as `import { type T } from \"./types.ts\"`, are followed, since the deploy needs their files. A dynamic import whose path is built at runtime, such as ``import(`./${name}.ts`)``, isn't followed: list those files in `include`. Code that can't be parsed fails the plan.\n\n" +
			"Files the function reads at runtime aren't imports, so list them in `include`. An import of a local file that doesn't exist, or that is outside `source_dir`, fails the plan. Symlinks are followed wherever they point, and the files are uploaded under the paths of the links.\n\n" +
			"The files are read when Terraform plans, and `supabase_edge_function` checks they are unchanged when it deploys.",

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
				Computed:            true,
			},
			"files": schema.SetAttribute{
				MarkdownDescription: edgeFunctionBundleFilesDescription,
				Computed:            true,
				ElementType:         types.StringType,
			},
			"checksum": schema.StringAttribute{
				MarkdownDescription: edgeFunctionBundleChecksumDescription,
				Computed:            true,
			},
		},
	}
}

func (d *edgeFunctionBundleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data EdgeFunctionBundleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	include, diags := bundleIncludePatterns(ctx, data.Include)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	bundle, err := buildEdgeFunctionBundle(data.SourceDir.ValueString(), data.Entrypoint.ValueString(), include)
	if err != nil {
		resp.Diagnostics.AddError("Unable to Bundle Edge Function", err.Error())
		return
	}

	if bundle.ImportMap == "" {
		data.ImportMap = types.StringNull()
	} else {
		data.ImportMap = types.StringValue(bundle.ImportMap)
	}
	files := make([]attr.Value, 0, len(bundle.Files))
	for _, name := range bundle.Names() {
		files = append(files, types.StringValue(name))
	}
	data.Files = types.SetValueMust(types.StringType, files)
	data.Checksum = types.StringValue(bundle.Checksum())

	tflog.Trace(ctx, "read edge function bundle", map[string]any{"files": len(files)})

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Returns the include patterns, skipping null elements.
func bundleIncludePatterns(ctx context.Context, include types.List) ([]string, diag.Diagnostics) {
	if include.IsNull() || include.IsUnknown() {
		return nil, nil
	}
	var elements []types.String
	if diags := include.ElementsAs(ctx, &elements, false); diags.HasError() {
		return nil, diags
	}
	var patterns []string
	for _, element := range elements {
		if !element.IsNull() && !element.IsUnknown() {
			patterns = append(patterns, element.ValueString())
		}
	}
	return patterns, nil
}
